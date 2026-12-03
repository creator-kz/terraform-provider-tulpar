// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &drsSettingsResource{base: needing("objects.etag")} })
}

// drsSettingsResource is a cluster's DRS settings in the site's seed; destroying it leaves them as they are.
type drsSettingsResource struct{ base }

var _ resource.ResourceWithImportState = &drsSettingsResource{}

type drsSettingsModel struct {
	ID              types.String `tfsdk:"id"`
	Cluster         types.String `tfsdk:"cluster"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	Automation      types.String `tfsdk:"automation"`
	Mode            types.String `tfsdk:"mode"`
	Threshold       types.Int64  `tfsdk:"threshold"`
	IntervalMin     types.Int64  `tfsdk:"interval_min"`
	Predictive      types.Bool   `tfsdk:"predictive"`
	AllowLocalDisks types.Bool   `tfsdk:"allow_local_disks"`
	CPUTargetPct    types.Int64  `tfsdk:"cpu_target_pct"`
	MemTargetPct    types.Int64  `tfsdk:"mem_target_pct"`
	Concurrency     types.Object `tfsdk:"concurrency"`
}

type drsConcurrencyModel struct {
	Cluster types.Int64 `tfsdk:"cluster"`
	Node    types.Int64 `tfsdk:"node"`
}

var drsConcurrencyTypes = map[string]attr.Type{"cluster": types.Int64Type, "node": types.Int64Type}

// keepInt64 is keepString's twin for a number inside a nested attribute: unchanged, it keeps the state's value.
type keepInt64 struct{}

func (keepInt64) Description(context.Context) string               { return "unchanged, it keeps its value" }
func (k keepInt64) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }
func (keepInt64) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

func (r *drsSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_drs_settings"
}

func (r *drsSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	elemInt := func(desc string, lo, hi int64) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: desc,
			Validators:    []validator.Int64{int64validator.Between(lo, hi)},
			PlanModifiers: []planmodifier.Int64{keepInt64{}}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A cluster's DRS settings, kept in the site's seed. What the configuration leaves out " +
			"stays as it acts now. Destroying the resource leaves the settings as they are (DRS is not switched off " +
			"by it). Each change carries the ETag read.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"enabled": optBool("DRS calculates the cluster's balance."),
			"automation": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "`manual` (recommendations only), `partial` (placement of new VMs) or `full` " +
					"(moves too).",
				Validators:    []validator.String{stringvalidator.OneOf("manual", "partial", "full")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"mode": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Balance by what VMs are `assigned` or by what they `used`.",
				Validators:          []validator.String{stringvalidator.OneOf("assigned", "used")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"threshold":         optInt("The migration threshold, 1–5.", int64validator.Between(1, 5)),
			"interval_min":      optInt("The calculation's interval, minutes (1–60).", int64validator.Between(1, 60)),
			"predictive":        optBool("Weigh the load's forecast."),
			"allow_local_disks": optBool("Move VMs with local disks too."),
			"cpu_target_pct":    optInt("The processors' target load, % (50–95).", int64validator.Between(50, 95)),
			"mem_target_pct":    optInt("The memory's target load, % (50–98).", int64validator.Between(50, 98)),
			"concurrency": schema.SingleNestedAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Moves at a time.",
				PlanModifiers:       []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Attributes: map[string]schema.Attribute{
					"cluster": elemInt("In the cluster (1–10).", 1, 10),
					"node":    elemInt("On a node (1–4).", 1, 4),
				}},
		},
	}
}

func (r *drsSettingsResource) read(ctx context.Context, m *drsSettingsModel, p private, diags *diag.Diagnostics) bool {
	st, err := drsRead(ctx, r.c, m.Cluster.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the cluster's DRS", err)
		return true
	}
	s := st.Settings
	m.ID = m.Cluster
	m.Enabled, m.Predictive = types.BoolValue(truthy(s["enabled"])), types.BoolValue(truthy(s["predictive"]))
	m.AllowLocalDisks = types.BoolValue(truthy(s["allow_local_disks"]))
	m.Automation, m.Mode = types.StringValue(asString(s["automation"])), types.StringValue(asString(s["mode"]))
	m.Threshold, m.IntervalMin = asInt64(s["threshold"]), asInt64(s["interval_min"])
	m.CPUTargetPct, m.MemTargetPct = asInt64(s["cpu_target_pct"]), asInt64(s["mem_target_pct"])
	conc, _ := s["concurrency"].(map[string]any)
	m.Concurrency = objectOf(ctx, drsConcurrencyTypes, drsConcurrencyModel{Cluster: asInt64(conc["cluster"]),
		Node: asInt64(conc["node"])}, diags)
	keepETag(ctx, p, st.SettingsETag, diags)
	return true
}

// put sends what is known of the settings; the API keeps the rest as it acts now.
func (r *drsSettingsResource) put(ctx context.Context, m drsSettingsModel, etag string, diags *diag.Diagnostics) {
	body := map[string]any{}
	for k, v := range map[string]types.Bool{"enabled": m.Enabled, "predictive": m.Predictive,
		"allow_local_disks": m.AllowLocalDisks} {
		if known(v) {
			body[k] = v.ValueBool()
		}
	}
	for k, v := range map[string]types.String{"automation": m.Automation, "mode": m.Mode} {
		if known(v) {
			body[k] = v.ValueString()
		}
	}
	for k, v := range map[string]types.Int64{"threshold": m.Threshold, "interval_min": m.IntervalMin,
		"cpu_target_pct": m.CPUTargetPct, "mem_target_pct": m.MemTargetPct} {
		if known(v) {
			body[k] = v.ValueInt64()
		}
	}
	var conc drsConcurrencyModel
	if known(m.Concurrency) && as(ctx, m.Concurrency, &conc, diags) {
		c := map[string]any{}
		for k, v := range map[string]types.Int64{"cluster": conc.Cluster, "node": conc.Node} {
			if known(v) {
				c[k] = v.ValueInt64()
			}
		}
		if len(c) > 0 {
			body["concurrency"] = c
		}
	}
	path := "/drs/" + url.PathEscape(m.Cluster.ValueString()) + "/settings"
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: path, Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the DRS settings", err)
	}
}

func (r *drsSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m drsSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if !r.read(ctx, &probe, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.AddError("No such cluster", "the cluster "+m.Cluster.ValueString()+" has no DRS here")
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, m, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *drsSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m drsSettingsModel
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

func (r *drsSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m drsSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

// Delete leaves the settings as they are: the cluster keeps its DRS.
func (r *drsSettingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *drsSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID == "" {
		resp.Diagnostics.AddError("Bad import id", "the cluster's name is expected")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
