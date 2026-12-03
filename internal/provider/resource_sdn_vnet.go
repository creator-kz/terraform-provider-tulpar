// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &vnetResource{base: needing("objects.etag")} })
}

// vnetAliasRE is a VNet's alias as EVI keeps it: ASCII letters, digits, single spaces and ( ) * + , - . / : ; < = > ?
// @ [ \ ] ^ _ — anything else EVI would change (transliterate, turn into spaces), and Terraform would see a change.
var vnetAliasRE = regexp.MustCompile(`^[(\x29-\x5Fa-z.]+(?: [(\x29-\x5Fa-z.]+)*$`)

// vnetResource is a VNet of a cluster's SDN, applied with each change.
type vnetResource struct{ base }

var _ resource.ResourceWithImportState = &vnetResource{}

type vnetModel struct {
	ID           types.String `tfsdk:"id"`
	Cluster      types.String `tfsdk:"cluster"`
	VNet         types.String `tfsdk:"vnet"`
	Zone         types.String `tfsdk:"zone"`
	Tag          types.Int64  `tfsdk:"tag"`
	Alias        types.String `tfsdk:"alias"`
	VLANAware    types.Bool   `tfsdk:"vlanaware"`
	IsolatePorts types.Bool   `tfsdk:"isolate_ports"`
	Pending      types.Bool   `tfsdk:"pending"`
}

func (r *vnetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sdn_vnet"
}

func (r *vnetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VNet of a cluster's SDN — the network guests' adapters name as their bridge. Each " +
			"change is applied in the cluster, one apply of a cluster at a time. The VNets the seed makes and the " +
			"IPAM's segments are not changed here.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/vnet1`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"vnet": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Up to 8 lower-case Latin letters and digits, a letter first.",
				Validators: []validator.String{stringvalidator.RegexMatches(sdnIDRE,
					"must be up to 8 lower-case Latin letters and digits, a letter first")}},
			"zone": schema.StringAttribute{Required: true, MarkdownDescription: "Its zone."},
			"tag": schema.Int64Attribute{Optional: true, MarkdownDescription: "The VLAN (zones `vlan`, `qinq`: 1–4094) " +
				"or the VNI (`vxlan`); a zone of tags needs it.",
				Validators: []validator.Int64{int64validator.Between(1, 16777215)}},
			"alias": schema.StringAttribute{Optional: true,
				MarkdownDescription: "A name for people: ASCII letters, digits, single spaces and `( ) * + , - . / : ; " +
					"< = > ? @ [ \\ ] ^ _` — as EVI keeps it (up to 256 characters).",
				Validators: []validator.String{stringvalidator.UTF8LengthAtMost(256),
					stringvalidator.RegexMatches(vnetAliasRE, "must be what EVI keeps as it is: ASCII letters, "+
						"digits, single spaces and ( ) * + , - . / : ; < = > ? @ [ \\ ] ^ _")}},
			"vlanaware": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Guests' adapters may carry VLANs inside it."},
			"isolate_ports": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Its guests do not reach each other directly."},
			"pending": pendingAttr,
		},
	}
}

func (r *vnetResource) read(ctx context.Context, m *vnetModel, p private, diags *diag.Diagnostics) bool {
	vnet := m.VNet.ValueString()
	obj, err := sdnFind(ctx, r.c, m.Cluster.ValueString(), "vnets", func(row map[string]any) bool {
		return asString(row["vnet"]) == vnet
	})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the VNet", err)
		return true
	}
	if obj == nil {
		return false
	}
	row := obj.row
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + vnet)
	m.Zone = types.StringValue(asString(row["zone"]))
	m.Tag = asInt64(row["tag"])
	m.Alias = strOrNull(asString(row["alias"]))
	m.VLANAware = types.BoolValue(truthy(row["vlanaware"]))
	m.IsolatePorts = types.BoolValue(truthy(row["isolate-ports"]))
	m.Pending = types.BoolValue(obj.pending)
	keepETag(ctx, p, obj.etag, diags)
	return true
}

func (r *vnetResource) body(m vnetModel, existing bool) map[string]any {
	b := map[string]any{"zone": m.Zone.ValueString(), "vlanaware": m.VLANAware.ValueBool(),
		"isolate_ports": m.IsolatePorts.ValueBool(), "existing": existing}
	if !m.Tag.IsNull() {
		b["tag"] = m.Tag.ValueInt64()
	}
	if !m.Alias.IsNull() {
		b["alias"] = m.Alias.ValueString()
	}
	return b
}

func (r *vnetResource) path(m vnetModel) string {
	return sdnPath(m.Cluster.ValueString(), "vnets", m.VNet.ValueString())
}

func (r *vnetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m vnetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The VNet exists", "Import it: terraform import <address> "+probe.ID.ValueString())
		}
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the VNet",
		client.Request{Method: "PUT", Path: r.path(m), Body: r.body(m, false)})
	saved := m
	if r.read(ctx, &saved, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
	}
}

func (r *vnetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m vnetModel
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

func (r *vnetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m vnetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the VNet",
		client.Request{Method: "PUT", Path: r.path(m), Body: r.body(m, true), IfMatch: etagOf(ctx, req.Private)})
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *vnetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m vnetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot delete the VNet",
		client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
}

func (r *vnetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, vnet, err := split2(req.ID, "«cluster/vnet»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vnet"), vnet)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
