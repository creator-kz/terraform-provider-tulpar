// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &poolResource{base: needing("pools")} })
}

type poolResource struct{ base }

type poolModel struct {
	ID       types.String `tfsdk:"id"`
	Cluster  types.String `tfsdk:"cluster"`
	Name     types.String `tfsdk:"name"`
	Title    types.String `tfsdk:"title"`
	Priority types.String `tfsdk:"priority"`
	Quota    types.Object `tfsdk:"quota"`
	AlertPct types.Int64  `tfsdk:"alert_pct"`
}

type quotaModel struct {
	VCPUs     types.Int64 `tfsdk:"vcpus"`
	MemoryGiB types.Int64 `tfsdk:"memory_gib"`
	DiskGiB   types.Int64 `tfsdk:"disk_gib"`
	Guests    types.Int64 `tfsdk:"guests"`
}

var quotaTypes = map[string]attr.Type{"vcpus": types.Int64Type, "memory_gib": types.Int64Type,
	"disk_gib": types.Int64Type, "guests": types.Int64Type}

func (r *poolResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_pool"
}

func (r *poolResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A pool of resources of a cluster: a team's quota of vCPU, memory, disk and guests and " +
			"the CPU priority of its guests. A nested pool is named with «/» (`prod/web`); the pool above it must be " +
			"managed by the console already. Guests join a pool by their own `pool`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "«cluster/name».",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "The pool's name; a nested one `parent/child`."},
			"title": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				MarkdownDescription: "What people read (the console shows it)."},
			"priority": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The CPU priority of its guests: `low`, `normal`, `high` or a weight `1`…`10000`; " +
					"none — the guests' own."},
			"quota": schema.SingleNestedAttribute{Optional: true,
				MarkdownDescription: "Its limits (whole numbers above zero); a limit not given — none.",
				Attributes: map[string]schema.Attribute{
					"vcpus":      schema.Int64Attribute{Optional: true, MarkdownDescription: "Virtual processors of its guests."},
					"memory_gib": schema.Int64Attribute{Optional: true, MarkdownDescription: "Memory of its guests, GiB."},
					"disk_gib":   schema.Int64Attribute{Optional: true, MarkdownDescription: "Disks of its guests, GiB."},
					"guests":     schema.Int64Attribute{Optional: true, MarkdownDescription: "Guests."},
				}},
			"alert_pct": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(90),
				MarkdownDescription: "Above this share of a limit (50…100) the pool raises an alert."},
		},
	}
}

// poolPath is the API's address of a pool («/» of a nested name as «~»).
func poolPath(cluster, name string) string {
	return "/pools/" + url.PathEscape(cluster) + "/" + url.PathEscape(strings.ReplaceAll(name, "/", "~"))
}

func (r *poolResource) body(ctx context.Context, m poolModel, existing bool, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"title": m.Title.ValueString(), "alert_pct": m.AlertPct.ValueInt64(), "existing": existing}
	if !m.Priority.IsNull() && m.Priority.ValueString() != "" {
		p := m.Priority.ValueString()
		if n, err := strconv.Atoi(p); err == nil {
			b["priority"] = n
		} else {
			b["priority"] = p
		}
	}
	if !m.Quota.IsNull() && !m.Quota.IsUnknown() {
		var q quotaModel
		diags.Append(m.Quota.As(ctx, &q, basetypes.ObjectAsOptions{})...)
		quota := map[string]int64{}
		for k, v := range map[string]types.Int64{"vcpus": q.VCPUs, "memory_gib": q.MemoryGiB, "disk_gib": q.DiskGiB,
			"guests": q.Guests} {
			if !v.IsNull() && !v.IsUnknown() {
				quota[k] = v.ValueInt64()
			}
		}
		if len(quota) > 0 {
			b["quota"] = quota
		}
	}
	return b
}

func (r *poolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m poolModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "pools") {
		return
	}
	body := r.body(ctx, m, false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	p := poolPath(m.Cluster.ValueString(), m.Name.ValueString())
	if _, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: p, Body: body}); err != nil {
		if client.CodeOf(err) == "exists" {
			resp.Diagnostics.AddError("The pool exists", fmt.Sprintf("%s\n\nImport it: terraform import %s %s/%s",
				err, "<address of this resource>", m.Cluster.ValueString(), m.Name.ValueString()))
			return
		}
		fail(&resp.Diagnostics, "Cannot create the pool", err)
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// read fills m from the API (its ETag into private); false — the pool is gone.
func (r *poolResource) read(ctx context.Context, m *poolModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: poolPath(m.Cluster.ValueString(), m.Name.ValueString())})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the pool", err)
		return true
	}
	var got struct {
		Cluster  string           `json:"cluster"`
		Name     string           `json:"name"`
		Title    string           `json:"title"`
		Priority any              `json:"priority"`
		Quota    map[string]int64 `json:"quota"`
		AlertPct int64            `json:"alert_pct"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the pool", err.Error())
		return true
	}
	m.ID = types.StringValue(got.Cluster + "/" + got.Name)
	m.Cluster, m.Name, m.Title = types.StringValue(got.Cluster), types.StringValue(got.Name), types.StringValue(got.Title)
	m.Priority = types.StringNull()
	if got.Priority != nil && fmt.Sprint(got.Priority) != "" {
		m.Priority = types.StringValue(strings.TrimSuffix(fmt.Sprint(got.Priority), ".0"))
	}
	m.AlertPct = types.Int64Value(got.AlertPct)
	if len(got.Quota) == 0 {
		m.Quota = types.ObjectNull(quotaTypes)
	} else {
		vals := map[string]attr.Value{}
		for k := range quotaTypes {
			if v, ok := got.Quota[k]; ok {
				vals[k] = types.Int64Value(v)
			} else {
				vals[k] = types.Int64Null()
			}
		}
		obj, d := types.ObjectValue(quotaTypes, vals)
		diags.Append(d...)
		m.Quota = obj
	}
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *poolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m poolModel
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

func (r *poolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m poolModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "pools") {
		return
	}
	body := r.body(ctx, m, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: poolPath(m.Cluster.ValueString(), m.Name.ValueString()),
		Body: body, IfMatch: etagOf(ctx, req.Private)})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot change the pool", err)
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *poolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m poolModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: poolPath(m.Cluster.ValueString(), m.Name.ValueString()),
		Query: url.Values{"confirm": {m.Name.ValueString()}}, IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the pool", err)
	}
}

func (r *poolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, name, err := split2(req.ID, "«cluster/name» (a nested pool: «cluster/parent/child»)")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
