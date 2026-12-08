// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &backupJobResource{base: needing("evi.backup")} })
}

var (
	backupJobIDRE    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	backupScheduleRE = regexp.MustCompile(`^[A-Za-z0-9 :,*/.-]{1,100}$`)
	backupKeep       = []string{"last", "daily", "weekly", "monthly"}
)

// backupJobResource is a backup job of EVI: when, where and which guests of a cluster EVI backs up itself (1.38.0).
type backupJobResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &backupJobResource{}
	_ resource.ResourceWithValidateConfig = &backupJobResource{}
)

type backupJobModel struct {
	ID          types.String `tfsdk:"id"`
	Cluster     types.String `tfsdk:"cluster"`
	JobID       types.String `tfsdk:"job_id"`
	Schedule    types.String `tfsdk:"schedule"`
	Storage     types.String `tfsdk:"storage"`
	Mode        types.String `tfsdk:"mode"`
	VMIDs       types.List   `tfsdk:"vmids"`
	Exclude     types.List   `tfsdk:"exclude"`
	KeepLast    types.Int64  `tfsdk:"keep_last"`
	KeepDaily   types.Int64  `tfsdk:"keep_daily"`
	KeepWeekly  types.Int64  `tfsdk:"keep_weekly"`
	KeepMonthly types.Int64  `tfsdk:"keep_monthly"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	Comment     types.String `tfsdk:"comment"`
}

func (r *backupJobResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_backup_job"
}

func (r *backupJobResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	guests := func(desc string) schema.ListAttribute {
		return schema.ListAttribute{ElementType: types.Int64Type, Optional: true, Computed: true,
			Default:             listdefault.StaticValue(types.ListValueMust(types.Int64Type, nil)),
			MarkdownDescription: desc,
			Validators: []validator.List{listvalidator.SizeAtMost(1000), listvalidator.UniqueValues(),
				listvalidator.ValueInt64sAre(int64validator.Between(100, 999999999))}}
	}
	keep := func(what string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, MarkdownDescription: "How many backups " + what + " are kept " +
			"(1–9999; none — this generation is not counted). Not with a storage of PBS: PBS keeps its own.",
			Validators: []validator.Int64{int64validator.Between(1, 9999)}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A backup job of EVI: when, to which backup storage and which guests of a cluster EVI " +
			"backs up itself (zstd), and how many backups it keeps. The console's page «Резервные копии» shows the " +
			"same jobs. Destroying it deletes the job, not the backups made. Needs the licence's function «backup».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "`c1/backup-0a1b2c3d4e5f`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "The cluster: `c1`."},
			"job_id": schema.StringAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace(),
					stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The job's id in EVI: given — the job is made under it; none — the site names it " +
					"`backup-<12 hex>`.",
				Validators: []validator.String{stringvalidator.RegexMatches(backupJobIDRE,
					"must be letters, digits, - and _ (up to 64)")}},
			"schedule": schema.StringAttribute{Required: true,
				MarkdownDescription: "When it runs, in EVI's calendar: `21:00`, `sun 01:00`, `*-*-* 02:30`.",
				Validators: []validator.String{stringvalidator.RegexMatches(backupScheduleRE,
					"must be EVI's calendar: letters, digits, spaces and :,*/.- (up to 100)")}},
			"storage": schema.StringAttribute{Required: true,
				MarkdownDescription: "The backup storage of EVI the backups go to: `backup-nfs`, `pbs1`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(bkStorageRE, "must be a storage's name")}},
			"mode": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("snapshot"),
				MarkdownDescription: "`snapshot` (default; the guest runs on), `suspend` or `stop`.",
				Validators:          []validator.String{stringvalidator.OneOf("snapshot", "suspend", "stop")}},
			"vmids":        guests("The guests backed up, by number; empty (default) — every guest of the cluster."),
			"exclude":      guests("With an empty `vmids`: the guests left out of every guest, by number."),
			"keep_last":    keep("in all"),
			"keep_daily":   keep("of different days"),
			"keep_weekly":  keep("of different weeks"),
			"keep_monthly": keep("of different months"),
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "false — the job does not run on its schedule (default true)."},
			"comment": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				MarkdownDescription: "A comment, one line (up to 200).", Validators: comment(false)},
		},
	}
}

func (r *backupJobResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var m backupJobModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.VMIDs.IsUnknown() || m.Exclude.IsUnknown() {
		return
	}
	if len(m.VMIDs.Elements()) > 0 && len(m.Exclude.Elements()) > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("exclude"), "exclude goes with every guest",
			"exclude leaves guests out of every guest of the cluster: give it with an empty vmids, or name the guests "+
				"in vmids only.")
	}
}

func (r *backupJobResource) path(m backupJobModel) string {
	return "/backup-jobs/" + url.PathEscape(m.Cluster.ValueString()) + "/" + url.PathEscape(m.JobID.ValueString())
}

func int64s(ctx context.Context, l types.List, diags *diag.Diagnostics) []int64 {
	var out []int64
	if !l.IsNull() && !l.IsUnknown() {
		diags.Append(l.ElementsAs(ctx, &out, false)...)
	}
	return out
}

// body is what the API takes of the job: every guest with those left out, or the guests named; the generations kept.
func (r *backupJobResource) body(ctx context.Context, m backupJobModel, diags *diag.Diagnostics) map[string]any {
	vmids, exclude := int64s(ctx, m.VMIDs, diags), int64s(ctx, m.Exclude, diags)
	body := map[string]any{"schedule": m.Schedule.ValueString(), "storage": m.Storage.ValueString(),
		"mode": m.Mode.ValueString(), "enabled": m.Enabled.ValueBool(), "comment": m.Comment.ValueString(),
		"selection": "all", "vmids": exclude}
	if len(vmids) > 0 {
		body["selection"], body["vmids"] = "vmids", vmids
	}
	keep := map[string]any{}
	for i, v := range []types.Int64{m.KeepLast, m.KeepDaily, m.KeepWeekly, m.KeepMonthly} {
		if !v.IsNull() && !v.IsUnknown() {
			keep[backupKeep[i]] = v.ValueInt64()
		}
	}
	body["keep"] = keep
	return body
}

func numbers(raw any) []attr.Value {
	out := []attr.Value{}
	for _, s := range strings.Split(fmt.Sprint(raw), ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			out = append(out, types.Int64Value(n))
		}
	}
	return out
}

// read reads the job as the site keeps it (false: there is none).
func (r *backupJobResource) read(ctx context.Context, m *backupJobModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the backup job", err)
		return true
	}
	var got map[string]any
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the backup job", err.Error())
		return true
	}
	str := func(k, def string) string {
		if v, ok := got[k]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return def
	}
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + m.JobID.ValueString())
	m.Schedule, m.Storage = types.StringValue(str("schedule", "")), types.StringValue(str("storage", ""))
	m.Mode, m.Comment = types.StringValue(str("mode", "snapshot")), types.StringValue(str("comment", ""))
	m.Enabled = types.BoolValue(str("enabled", "1") != "0")
	none := []attr.Value{}
	vmids, exclude := numbers(str("vmid", "")), numbers(str("exclude", ""))
	if str("all", "0") == "1" {
		vmids = none
	} else {
		exclude = none
	}
	m.VMIDs, m.Exclude = types.ListValueMust(types.Int64Type, vmids), types.ListValueMust(types.Int64Type, exclude)
	kept := map[string]int64{}
	for _, part := range strings.Split(str("prune-backups", ""), ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if n, err := strconv.ParseInt(v, 10, 64); ok && err == nil {
			kept[strings.TrimPrefix(k, "keep-")] = n
		}
	}
	for i, dst := range []*types.Int64{&m.KeepLast, &m.KeepDaily, &m.KeepWeekly, &m.KeepMonthly} {
		if n, ok := kept[backupKeep[i]]; ok {
			*dst = types.Int64Value(n)
		} else {
			*dst = types.Int64Null()
		}
	}
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *backupJobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m backupJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := r.body(ctx, m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.JobID.IsNull() && !m.JobID.IsUnknown() {
		probe := m
		if r.read(ctx, &probe, nil, &resp.Diagnostics) {
			if !resp.Diagnostics.HasError() {
				resp.Diagnostics.AddError("The backup job exists",
					"Import it: terraform import <address> "+m.Cluster.ValueString()+"/"+m.JobID.ValueString())
			}
			return
		}
		if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.path(m), Body: body}); err != nil {
			fail(&resp.Diagnostics, "Cannot make the backup job", err)
			return
		}
	} else {
		got, _, err := r.c.Change(ctx, client.Request{Method: "POST",
			Path: "/backup-jobs/" + url.PathEscape(m.Cluster.ValueString()), Body: body})
		if err != nil {
			fail(&resp.Diagnostics, "Cannot make the backup job", err)
			return
		}
		var made struct {
			ID string `json:"id"`
		}
		if err := got.JSON(&made); err != nil || made.ID == "" {
			resp.Diagnostics.AddError("Cannot make the backup job", "the site did not name the job it made")
			return
		}
		m.JobID = types.StringValue(made.ID)
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) && !resp.Diagnostics.HasError() {
		resp.Diagnostics.AddError("Cannot read the backup job", "the job made is not there")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *backupJobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m backupJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *backupJobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m backupJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := r.body(ctx, m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.path(m), Body: body,
		IfMatch: etagOf(ctx, req.Private)}); err != nil {
		fail(&resp.Diagnostics, "Cannot save the backup job", err)
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *backupJobResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m backupJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.path(m)}); err != nil &&
		!client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the backup job", err)
	}
}

func (r *backupJobResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	cluster, job, err := split2(req.ID, "«cluster/job id»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("job_id"), job)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
