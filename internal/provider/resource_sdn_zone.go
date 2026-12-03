// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &zoneResource{base: needing("objects.etag")} })
}

// zoneResource is a zone of a cluster's SDN: simple, VLAN, QinQ or VXLAN, applied with each change.
type zoneResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &zoneResource{}
	_ resource.ResourceWithValidateConfig = &zoneResource{}
)

type zoneModel struct {
	ID      types.String `tfsdk:"id"`
	Cluster types.String `tfsdk:"cluster"`
	Zone    types.String `tfsdk:"zone"`
	Type    types.String `tfsdk:"type"`
	Bridge  types.String `tfsdk:"bridge"`
	Tag     types.Int64  `tfsdk:"tag"`
	Peers   types.Set    `tfsdk:"peers"`
	MTU     types.Int64  `tfsdk:"mtu"`
	Nodes   types.Set    `tfsdk:"nodes"`
	Pending types.Bool   `tfsdk:"pending"`
}

func (r *zoneResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sdn_zone"
}

func (r *zoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A zone of a cluster's SDN — simple, VLAN, QinQ or VXLAN (EVPN zones come with the SDN " +
			"fabric of the seed). Each change is applied in the cluster (`POST /sdn/{cluster}/apply`), one apply of a " +
			"cluster at a time. The default zone and the zones the seed makes are not changed here.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/zone1`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"zone": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Up to 8 lower-case Latin letters and digits, a letter first.",
				Validators: []validator.String{stringvalidator.RegexMatches(sdnIDRE,
					"must be up to 8 lower-case Latin letters and digits, a letter first")}},
			"type": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "`simple`, `vlan`, `qinq` or `vxlan`.",
				Validators:          []validator.String{stringvalidator.OneOf("simple", "vlan", "qinq", "vxlan")}},
			"bridge": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The nodes' bridge (`vlan` and `qinq`, which need it)."},
			"tag": schema.Int64Attribute{Optional: true, MarkdownDescription: "The service VLAN (`qinq`, which needs it).",
				Validators: []validator.Int64{int64validator.Between(1, 4094)}},
			"peers": schema.SetAttribute{ElementType: types.StringType, Optional: true, Computed: true,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The IPv4 addresses of the VXLAN's nodes (`vxlan`); left out — the cluster's nodes."},
			"mtu": schema.Int64Attribute{Optional: true, MarkdownDescription: "576–65520; left out — EVI's.",
				Validators: []validator.Int64{int64validator.Between(576, 65520)}},
			"nodes": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "The nodes the zone is on (of this cluster); left out — every node.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)}},
			"pending": pendingAttr,
		},
	}
}

func (r *zoneResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Type.IsUnknown() || m.Type.IsNull() {
		return
	}
	t := m.Type.ValueString()
	needs := func(name string, v interface{ IsNull() bool }, want bool, why string) {
		switch {
		case want && v.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root(name), "Missing "+name, why)
		case !want && !v.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root(name), "Not of this zone", "A "+t+" zone takes no "+name+".")
		}
	}
	needs("bridge", m.Bridge, t == "vlan" || t == "qinq", "A "+t+" zone needs the nodes' bridge.")
	needs("tag", m.Tag, t == "qinq", "A qinq zone needs its service VLAN (tag).")
	if t != "vxlan" && !m.Peers.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("peers"), "Not of this zone", "Only a vxlan zone has peers.")
	}
	if !m.Peers.IsNull() && !m.Peers.IsUnknown() {
		var peers []types.String
		resp.Diagnostics.Append(m.Peers.ElementsAs(ctx, &peers, false)...)
		for _, p := range peers {
			if ip := net.ParseIP(p.ValueString()); !p.IsUnknown() && (ip == nil || ip.To4() == nil) {
				resp.Diagnostics.AddAttributeError(path.Root("peers"), "Not an IPv4 address",
					p.ValueString()+": the VXLAN's nodes are IPv4 addresses.")
			}
		}
	}
}

func (r *zoneResource) read(ctx context.Context, m *zoneModel, p private, diags *diag.Diagnostics) bool {
	zone := m.Zone.ValueString()
	obj, err := sdnFind(ctx, r.c, m.Cluster.ValueString(), "zones", func(row map[string]any) bool {
		return asString(row["zone"]) == zone
	})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the zone", err)
		return true
	}
	if obj == nil {
		return false
	}
	row := obj.row
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + zone)
	m.Type = types.StringValue(asString(row["type"]))
	m.Bridge = strOrNull(asString(row["bridge"]))
	m.Tag, m.MTU = asInt64(row["tag"]), asInt64(row["mtu"])
	m.Peers = setOrNull(ctx, asList(row["peers"]), diags)
	m.Nodes = setOrNull(ctx, asList(row["nodes"]), diags)
	m.Pending = types.BoolValue(obj.pending)
	keepETag(ctx, p, obj.etag, diags)
	return true
}

// body is what PUT takes; peers only when configured (left out, the API takes the cluster's nodes again).
func (r *zoneResource) body(ctx context.Context, m zoneModel, peers bool, existing bool, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"type": m.Type.ValueString(), "existing": existing}
	if !m.Bridge.IsNull() {
		b["bridge"] = m.Bridge.ValueString()
	}
	if !m.Tag.IsNull() {
		b["tag"] = m.Tag.ValueInt64()
	}
	if !m.MTU.IsNull() {
		b["mtu"] = m.MTU.ValueInt64()
	}
	if peers && !m.Peers.IsNull() && !m.Peers.IsUnknown() {
		b["peers"] = stringsOf(ctx, m.Peers, diags)
	}
	if !m.Nodes.IsNull() && !m.Nodes.IsUnknown() {
		b["nodes"] = stringsOf(ctx, m.Nodes, diags)
	}
	return b
}

func (r *zoneResource) path(m zoneModel) string {
	return sdnPath(m.Cluster.ValueString(), "zones", m.Zone.ValueString())
}

// peersGiven: the configuration names the peers.
func peersGiven(ctx context.Context, cfg interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}, diags *diag.Diagnostics) bool {
	var v types.Set
	diags.Append(cfg.GetAttribute(ctx, path.Root("peers"), &v)...)
	return !v.IsNull()
}

func (r *zoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The zone exists", "Import it: terraform import <address> "+probe.ID.ValueString())
		}
		return
	}
	body := r.body(ctx, m, peersGiven(ctx, req.Config, &resp.Diagnostics), false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the zone",
		client.Request{Method: "PUT", Path: r.path(m), Body: body})
	saved := m // what was saved stays in the state even when its apply failed (the plan then shows pending)
	if r.read(ctx, &saved, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
	}
}

func (r *zoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m zoneModel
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

func (r *zoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := r.body(ctx, m, peersGiven(ctx, req.Config, &resp.Diagnostics), true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the zone",
		client.Request{Method: "PUT", Path: r.path(m), Body: body, IfMatch: etagOf(ctx, req.Private)})
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *zoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m zoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot delete the zone",
		client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
}

func (r *zoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, zone, err := split2(req.ID, "«cluster/zone»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone"), zone)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
