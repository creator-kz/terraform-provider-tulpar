// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &haResource{base: needing("objects.etag")} })
}

// haResource is a guest under HA: EVI's HA manager keeps it started (or stopped, disabled, ignored) and restarts or
// relocates it when its node fails.
type haResource struct{ base }

var _ resource.ResourceWithImportState = &haResource{}

type haModel struct {
	ID          types.String `tfsdk:"id"`
	Kind        types.String `tfsdk:"kind"`
	Cluster     types.String `tfsdk:"cluster"`
	VMID        types.Int64  `tfsdk:"vmid"`
	State       types.String `tfsdk:"state"`
	MaxRestart  types.Int64  `tfsdk:"max_restart"`
	MaxRelocate types.Int64  `tfsdk:"max_relocate"`
	Comment     types.String `tfsdk:"comment"`
}

// haPlural is the API's collection of a kind of guest.
var haPlural = map[string]string{"vm": "vms", "container": "containers"}

func (r *haResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ha"
}

func (r *haResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	limit := []validator.Int64{int64validator.Between(0, 10)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VM or a container under HA: EVI's HA manager keeps it in its state and restarts or " +
			"relocates it when its node fails. A guest in an availability group gets its HA from the group — give " +
			"it no `tulpar_ha` (and a group's member is taken out of HA only with the group). Each change carries " +
			"the ETag read.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "`vm/c1/101`, `container/c1/103`."},
			"kind": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("vm"),
				MarkdownDescription: "`vm` (default) or `container`.",
				Validators:          []validator.String{stringvalidator.OneOf("vm", "container")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"vmid": schema.Int64Attribute{Required: true, MarkdownDescription: "The guest's number.",
				Validators:    []validator.Int64{int64validator.Between(100, 999999999)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"state": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("started"),
				MarkdownDescription: "`started` (default), `stopped`, `disabled` or `ignored`.",
				Validators:          []validator.String{stringvalidator.OneOf("started", "stopped", "disabled", "ignored")}},
			"max_restart": optInt("Restarts on its node before it is relocated (0–10; left out — as it is, EVI's 1 "+
				"for a new one).", limit...),
			"max_relocate": optInt("Relocations to other nodes before it is given up (0–10; left out — as it is, "+
				"EVI's 1 for a new one).", limit...),
			"comment": schema.StringAttribute{Optional: true, MarkdownDescription: "A comment, one line.", Validators: []validator.String{
				stringvalidator.LengthBetween(1, 200), stringvalidator.RegexMatches(oneLineRE, "must be one line")}},
		},
	}
}

func (r *haResource) haPath(m haModel) string {
	return fmt.Sprintf("/%s/%s/%d/ha", haPlural[m.Kind.ValueString()], url.PathEscape(m.Cluster.ValueString()),
		m.VMID.ValueInt64())
}

// read is the guest's HA: false — not under HA (or no such guest).
func (r *haResource) read(ctx context.Context, m *haModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.haPath(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the guest's HA", err)
		return true
	}
	var got struct {
		Managed     bool   `json:"managed"`
		State       string `json:"state"`
		MaxRestart  *int64 `json:"max_restart"`
		MaxRelocate *int64 `json:"max_relocate"`
		Comment     string `json:"comment"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the guest's HA", err.Error())
		return true
	}
	if !got.Managed {
		return false
	}
	m.ID = types.StringValue(fmt.Sprintf("%s/%s/%d", m.Kind.ValueString(), m.Cluster.ValueString(), m.VMID.ValueInt64()))
	m.State = types.StringValue(got.State)
	m.MaxRestart, m.MaxRelocate = types.Int64PointerValue(got.MaxRestart), types.Int64PointerValue(got.MaxRelocate)
	m.Comment = strOrNull(got.Comment)
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

// put sends what the configuration says (a comment removed — sent empty, EVI deletes it).
func (r *haResource) put(ctx context.Context, m haModel, had *haModel, etag string, diags *diag.Diagnostics) {
	body := map[string]any{"state": m.State.ValueString()}
	for k, v := range map[string]types.Int64{"max_restart": m.MaxRestart, "max_relocate": m.MaxRelocate} {
		if known(v) {
			body[k] = v.ValueInt64()
		}
	}
	if known(m.Comment) {
		body["comment"] = m.Comment.ValueString()
	} else if had != nil && !had.Comment.IsNull() {
		body["comment"] = ""
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.haPath(m), Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot put the guest under HA", err)
	}
}

func (r *haResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m haModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The guest is under HA already",
				"Import it: terraform import <address> "+probe.ID.ValueString()+
					" (a member of an availability group gets its HA from the group: give it no tulpar_ha)")
		}
		return
	}
	r.put(ctx, m, nil, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.AddError("Cannot read the guest's HA", "the guest is not under HA after the change")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *haResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m haModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.State.RemoveResource(ctx)
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *haResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was haModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, &was, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.AddError("Cannot read the guest's HA", "the guest is not under HA after the change")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *haResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m haModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.haPath(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot take the guest out of HA", err)
	}
}

func (r *haResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	var vmid int64
	var err error
	if len(parts) == 3 {
		vmid, err = strconv.ParseInt(parts[2], 10, 64)
	}
	if len(parts) != 3 || haPlural[parts[0]] == "" || parts[1] == "" || err != nil || vmid < 100 {
		resp.Diagnostics.AddError("Bad import id", "«vm/cluster/vmid» or «container/cluster/vmid» is expected")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("kind"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), vmid)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
