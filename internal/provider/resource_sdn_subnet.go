// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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
	resources = append(resources, func() resource.Resource { return &subnetResource{base: needing("objects.etag")} })
}

var dhcpRangeRE = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}-\d{1,3}(\.\d{1,3}){3}$`)

// subnetResource is an IPv4 subnet of a VNet of a cluster's SDN, applied with each change.
type subnetResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &subnetResource{}
	_ resource.ResourceWithValidateConfig = &subnetResource{}
)

type subnetModel struct {
	ID        types.String `tfsdk:"id"`
	Cluster   types.String `tfsdk:"cluster"`
	VNet      types.String `tfsdk:"vnet"`
	CIDR      types.String `tfsdk:"cidr"`
	Gateway   types.String `tfsdk:"gateway"`
	SNAT      types.Bool   `tfsdk:"snat"`
	DHCPRange types.List   `tfsdk:"dhcp_range"`
	Pending   types.Bool   `tfsdk:"pending"`
}

func (r *subnetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sdn_subnet"
}

func (r *subnetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An IPv4 subnet of a VNet of a cluster's SDN: its gateway, SNAT and DHCP ranges. Each " +
			"change is applied in the cluster, one apply of a cluster at a time.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "`c1/vnet1/10.10.0.0/24`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"vnet":    schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Its VNet."},
			"cidr": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "The network: `10.10.0.0/24` (its address, not a host's)."},
			"gateway": schema.StringAttribute{Optional: true, MarkdownDescription: "A host address inside it."},
			"snat": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Its guests go out with the node's address."},
			"dhcp_range": schema.ListAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "DHCP's ranges, each `first-last`: `10.10.0.100-10.10.0.199`.",
				Validators: []validator.List{listvalidator.SizeAtLeast(1), listvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(dhcpRangeRE, "must be first-last: 10.10.0.100-10.10.0.199"))}},
			"pending": pendingAttr,
		},
	}
}

func (r *subnetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cidr types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("cidr"), &cidr)...)
	if cidr.IsNull() || cidr.IsUnknown() {
		return
	}
	if ip, n, err := net.ParseCIDR(cidr.ValueString()); err != nil || ip.To4() == nil || !ip.Equal(n.IP) {
		resp.Diagnostics.AddAttributeError(path.Root("cidr"), "Not an IPv4 network",
			cidr.ValueString()+": an IPv4 network with its own address (10.10.0.0/24, not 10.10.0.5/24) is expected.")
	}
}

// key is the subnet's name in the API's paths: «10.10.0.0-24».
func (m subnetModel) key() string { return strings.Replace(m.CIDR.ValueString(), "/", "-", 1) }

func (r *subnetResource) path(m subnetModel) string {
	return sdnPath(m.Cluster.ValueString(), "vnets", m.VNet.ValueString(), "subnets", m.key())
}

// ranges are EVI's DHCP ranges («start-address=A,end-address=B», one or a list) as «A-B».
func ranges(v any) []string {
	var raw []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			raw = append(raw, asString(e))
		}
	case nil:
	default:
		raw = []string{asString(v)}
	}
	var out []string
	for _, r := range raw {
		var lo, hi string
		for _, kv := range strings.Split(r, ",") {
			k, val, _ := strings.Cut(strings.TrimSpace(kv), "=")
			switch k {
			case "start-address":
				lo = val
			case "end-address":
				hi = val
			}
		}
		if lo != "" && hi != "" {
			out = append(out, lo+"-"+hi)
		}
	}
	return out
}

func (r *subnetResource) read(ctx context.Context, m *subnetModel, p private, diags *diag.Diagnostics) bool {
	vnet, cidr := m.VNet.ValueString(), m.CIDR.ValueString()
	obj, err := sdnFind(ctx, r.c, m.Cluster.ValueString(), "subnets", func(row map[string]any) bool {
		got := asString(row["cidr"])
		if got == "" { // EVI's id: «zone-10.10.0.0-24»
			id := asString(row["subnet"])
			if i := strings.Index(id, "-"); i > 0 {
				got = id[i+1:]
				if j := strings.LastIndex(got, "-"); j > 0 {
					got = got[:j] + "/" + got[j+1:]
				}
			}
		}
		return asString(row["vnet"]) == vnet && got == cidr
	})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the subnet", err)
		return true
	}
	if obj == nil {
		return false
	}
	row := obj.row
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + vnet + "/" + cidr)
	m.Gateway = strOrNull(asString(row["gateway"]))
	m.SNAT = types.BoolValue(truthy(row["snat"]))
	if rs := ranges(row["dhcp-range"]); len(rs) > 0 {
		list, d := types.ListValueFrom(ctx, types.StringType, rs)
		diags.Append(d...)
		m.DHCPRange = list
	} else {
		m.DHCPRange = types.ListNull(types.StringType)
	}
	m.Pending = types.BoolValue(obj.pending)
	keepETag(ctx, p, obj.etag, diags)
	return true
}

func (r *subnetResource) body(ctx context.Context, m subnetModel, existing bool, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"snat": m.SNAT.ValueBool(), "existing": existing}
	if !m.Gateway.IsNull() {
		b["gateway"] = m.Gateway.ValueString()
	}
	if !m.DHCPRange.IsNull() && !m.DHCPRange.IsUnknown() {
		var rs []string
		diags.Append(m.DHCPRange.ElementsAs(ctx, &rs, false)...)
		b["dhcp_range"] = rs
	}
	return b
}

func (r *subnetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m subnetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The subnet exists", "Import it: terraform import <address> "+probe.ID.ValueString())
		}
		return
	}
	body := r.body(ctx, m, false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the subnet",
		client.Request{Method: "PUT", Path: r.path(m), Body: body})
	saved := m
	if r.read(ctx, &saved, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
	}
}

func (r *subnetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m subnetModel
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

func (r *subnetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m subnetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := r.body(ctx, m, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot save the subnet",
		client.Request{Method: "PUT", Path: r.path(m), Body: body, IfMatch: etagOf(ctx, req.Private)})
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *subnetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m subnetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	sdnChange(ctx, r.c, m.Cluster.ValueString(), &resp.Diagnostics, "Cannot delete the subnet",
		client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
}

func (r *subnetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || !strings.Contains(parts[2], "/") {
		resp.Diagnostics.AddError("Bad import id", "«cluster/vnet/10.10.0.0/24» is expected")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vnet"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cidr"), parts[2])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
