// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &segmentResource{base: needing("ipam")} })
}

// the segment's settings its own ETag covers (its reservations are their own resources)
var segmentKeys = []string{"id", "pool", "tenant", "cidr", "vni", "gateway", "snat", "owner"}

// segmentResource is a segment of the IPAM: a VNet with its subnet and VNI in every cluster, allocated from a pool.
type segmentResource struct{ base }

var _ resource.ResourceWithImportState = &segmentResource{}

type segmentModel struct {
	ID      types.String `tfsdk:"id"`
	Segment types.String `tfsdk:"segment"`
	Pool    types.String `tfsdk:"pool"`
	Tenant  types.String `tfsdk:"tenant"`
	Prefix  types.Int64  `tfsdk:"prefix"`
	Owner   types.String `tfsdk:"owner"`
	SNAT    types.Bool   `tfsdk:"snat"`
	CIDR    types.String `tfsdk:"cidr"`
	VNI     types.Int64  `tfsdk:"vni"`
	Gateway types.String `tfsdk:"gateway"`
}

func (r *segmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ipam_segment"
}

func (r *segmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepInt := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A segment of the SDN fabric's IPAM: the first free subnet and VNI of its pool, made a " +
			"VNet with its subnet in every cluster (and its tenant — a VRF of its own — when new). Each change is " +
			"applied in every cluster (`POST /ipam/apply`). Released only without guests' adapters in it. Needs the " +
			"licence's function «IPAM».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its name."},
			"segment": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Its name — the VNet's: up to 8 lower-case Latin letters and digits, a letter first.",
				Validators: []validator.String{stringvalidator.RegexMatches(sdnIDRE,
					"must be up to 8 lower-case Latin letters and digits, a letter first")}},
			"pool": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The IPAM pool it is allocated from."},
			"tenant": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Its tenant — a zone with a VRF of its own (made with its first segment, removed " +
					"with its last); left out — the fabric's shared zone.",
				Validators: []validator.String{stringvalidator.RegexMatches(sdnIDRE,
					"must be up to 8 lower-case Latin letters and digits, a letter first")}},
			"prefix": schema.Int64Attribute{Optional: true, Computed: true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace(), int64planmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its prefix length; left out — its pool's.",
				Validators:          []validator.Int64{int64validator.Between(16, 29)}},
			"owner": schema.StringAttribute{Optional: true, MarkdownDescription: "Who it is for: one line of up to " +
				"120 characters.", Validators: []validator.String{stringvalidator.UTF8LengthAtMost(120),
				stringvalidator.LengthAtLeast(1), stringvalidator.RegexMatches(oneLineRE,
					"must be one line without spaces at its ends")}},
			"snat": schema.BoolAttribute{Optional: true, Computed: true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its guests go out through the exit nodes' SNAT; left out — its pool's."},
			"cidr": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "Its subnet (allocated)."},
			"vni": schema.Int64Attribute{Computed: true, PlanModifiers: keepInt,
				MarkdownDescription: "Its VNI (allocated)."},
			"gateway": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "Its gateway: the subnet's first address."},
		},
	}
}

func (r *segmentResource) fill(ctx context.Context, m *segmentModel, seg map[string]any, p private, diags *diag.Diagnostics) {
	m.ID = types.StringValue(asString(seg["id"]))
	m.Pool = types.StringValue(asString(seg["pool"]))
	m.Tenant = strOrNull(asString(seg["tenant"]))
	m.Owner = strOrNull(asString(seg["owner"]))
	m.SNAT = types.BoolValue(truthy(seg["snat"]))
	cidr := asString(seg["cidr"])
	m.CIDR, m.VNI, m.Gateway = types.StringValue(cidr), asInt64(seg["vni"]), types.StringValue(asString(seg["gateway"]))
	if _, bits, ok := strings.Cut(cidr, "/"); ok {
		m.Prefix = asInt64(bits)
	}
	keepETag(ctx, p, settingsTag(seg, segmentKeys...), diags)
}

func (r *segmentResource) read(ctx context.Context, m *segmentModel, p private, diags *diag.Diagnostics) bool {
	v, err := readIPAM(ctx, r.c)
	if err != nil {
		fail(diags, "Cannot read the IPAM", err)
		return true
	}
	seg := v.segment(m.Segment.ValueString())
	if seg == nil {
		return false
	}
	r.fill(ctx, m, seg, p, diags)
	return true
}

func (r *segmentResource) now(id string) func(*ipamView) string {
	return func(v *ipamView) string { return settingsTag(v.segment(id), segmentKeys...) }
}

func (r *segmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m segmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	id := m.Segment.ValueString()
	body := map[string]any{"id": id, "pool": m.Pool.ValueString()}
	if !m.Tenant.IsNull() {
		body["tenant"] = m.Tenant.ValueString()
	}
	if !m.Prefix.IsNull() && !m.Prefix.IsUnknown() {
		body["prefix"] = m.Prefix.ValueInt64()
	}
	if !m.Owner.IsNull() {
		body["owner"] = m.Owner.ValueString()
	}
	if !m.SNAT.IsNull() && !m.SNAT.IsUnknown() {
		body["snat"] = m.SNAT.ValueBool()
	}
	applied := false
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot allocate the segment", "", true, r.now(id), func(v *ipamView) error {
		if v.segment(id) != nil {
			return errors.New("the segment exists: import it (terraform import <address> " + id + ")")
		}
		if _, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: "/ipam/segments", Body: body,
			IfMatch: v.Digest}); err != nil {
			return err
		}
		applied = true
		return ipamApply(ctx, r.c)
	})
	if applied { // allocated: in the state even when the apply failed (then it is replaced or kept by the person)
		saved := m
		if r.read(ctx, &saved, resp.Private, &resp.Diagnostics) {
			resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
		}
	}
}

func (r *segmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m segmentModel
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

func (r *segmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m segmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	id := m.Segment.ValueString()
	body := map[string]any{"snat": m.SNAT.ValueBool(), "owner": nil}
	if !m.Owner.IsNull() {
		body["owner"] = m.Owner.ValueString()
	}
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot change the segment", etagOf(ctx, req.Private), true, r.now(id),
		func(v *ipamView) error {
			if _, _, err := r.c.Change(ctx, client.Request{Method: "PATCH", Path: ipamSegmentPath(id), Body: body,
				IfMatch: v.Digest}); err != nil {
				return err
			}
			return ipamApply(ctx, r.c)
		})
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *segmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m segmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	id := m.Segment.ValueString()
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot release the segment", etagOf(ctx, req.Private), true, r.now(id),
		func(v *ipamView) error {
			if v.segment(id) == nil {
				return nil
			}
			if _, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: ipamSegmentPath(id),
				Query: url.Values{"confirm": {id}}, IfMatch: v.Digest}); err != nil {
				return err
			}
			return ipamApply(ctx, r.c)
		})
}

func (r *segmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("segment"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
