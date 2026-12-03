// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"net/url"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &ipamPoolResource{base: needing("ipam")} })
}

var (
	ipamPoolRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)
	vniRangeRE = regexp.MustCompile(`^\d{1,8}-\d{1,8}$`)
	poolKeys   = []string{"name", "cidr", "vni", "prefix", "reserve_first", "snat", "description"}
)

// ipamPoolResource is a pool of address space and VNIs of the SDN fabric's IPAM.
type ipamPoolResource struct{ base }

var _ resource.ResourceWithImportState = &ipamPoolResource{}

type ipamPoolModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	CIDR         types.String `tfsdk:"cidr"`
	VNI          types.String `tfsdk:"vni"`
	Prefix       types.Int64  `tfsdk:"prefix"`
	ReserveFirst types.Int64  `tfsdk:"reserve_first"`
	SNAT         types.Bool   `tfsdk:"snat"`
	Description  types.String `tfsdk:"description"`
}

func (r *ipamPoolResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ipam_pool"
}

func (r *ipamPoolResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A pool of address space and VNIs of the SDN fabric's IPAM, from which segments are " +
			"allocated. A pool with segments keeps its network and its VNIs; it is deleted without segments. Needs " +
			"the licence's function «IPAM».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its name."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Up to 20 lower-case Latin letters, digits and `-`, a letter first.",
				Validators: []validator.String{stringvalidator.RegexMatches(ipamPoolRE,
					"must be up to 20 lower-case Latin letters, digits and -, a letter first")}},
			"cidr": schema.StringAttribute{Required: true, MarkdownDescription: "Its IPv4 network: `10.240.0.0/16`."},
			"vni": schema.StringAttribute{Required: true, MarkdownDescription: "Its VNIs: `30000-30999`.",
				Validators: []validator.String{stringvalidator.RegexMatches(vniRangeRE, "must be first-last: 30000-30999")}},
			"prefix": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(24),
				MarkdownDescription: "A segment's prefix length unless it says its own (16–29).",
				Validators:          []validator.Int64{int64validator.Between(16, 29)}},
			"reserve_first": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(10),
				MarkdownDescription: "The first addresses of a segment kept for static servers (0–1000).",
				Validators:          []validator.Int64{int64validator.Between(0, 1000)}},
			"snat": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "A segment's SNAT unless it says its own."},
			"description": schema.StringAttribute{Optional: true, Validators: comment(true),
				MarkdownDescription: "One line of up to 200 characters."},
		},
	}
}

func (r *ipamPoolResource) fill(ctx context.Context, m *ipamPoolModel, pool map[string]any, p private, diags *diag.Diagnostics) {
	m.ID = types.StringValue(asString(pool["name"]))
	m.CIDR, m.VNI = types.StringValue(asString(pool["cidr"])), types.StringValue(asString(pool["vni"]))
	m.Prefix, m.ReserveFirst = asInt64(pool["prefix"]), asInt64(pool["reserve_first"])
	m.SNAT = types.BoolValue(truthy(pool["snat"]))
	m.Description = strOrNull(asString(pool["description"]))
	keepETag(ctx, p, settingsTag(pool, poolKeys...), diags)
}

func (r *ipamPoolResource) read(ctx context.Context, m *ipamPoolModel, p private, diags *diag.Diagnostics) bool {
	v, err := readIPAM(ctx, r.c)
	if err != nil {
		fail(diags, "Cannot read the IPAM", err)
		return true
	}
	pool := v.pool(m.Name.ValueString())
	if pool == nil {
		return false
	}
	r.fill(ctx, m, pool, p, diags)
	return true
}

func (r *ipamPoolResource) put(ctx context.Context, m ipamPoolModel, was string, diags *diag.Diagnostics) {
	name := m.Name.ValueString()
	body := map[string]any{"cidr": m.CIDR.ValueString(), "vni": m.VNI.ValueString(), "prefix": m.Prefix.ValueInt64(),
		"reserve_first": m.ReserveFirst.ValueInt64(), "snat": m.SNAT.ValueBool()}
	if !m.Description.IsNull() {
		body["description"] = m.Description.ValueString()
	}
	r.ipamChange(ctx, diags, "Cannot save the pool", was, false,
		func(v *ipamView) string { return settingsTag(v.pool(name), poolKeys...) },
		func(v *ipamView) error {
			if was == "" && v.pool(name) != nil {
				return errors.New("the pool exists: import it (terraform import <address> " + name + ")")
			}
			_, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/ipam/pools/" + url.PathEscape(name),
				Body: body, IfMatch: v.Digest})
			return err
		})
}

func (r *ipamPoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ipamPoolModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *ipamPoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ipamPoolModel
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

func (r *ipamPoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m ipamPoolModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *ipamPoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ipamPoolModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	name := m.Name.ValueString()
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot delete the pool", etagOf(ctx, req.Private), false,
		func(v *ipamView) string { return settingsTag(v.pool(name), poolKeys...) },
		func(v *ipamView) error {
			if v.pool(name) == nil {
				return nil
			}
			_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: "/ipam/pools/" + url.PathEscape(name),
				IfMatch: v.Digest})
			return err
		})
}

func (r *ipamPoolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
