// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &reservationResource{base: needing("ipam")} })
}

var (
	reservationNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	macRE             = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	reservationKeys   = []string{"ip", "name", "mac"}
)

// reservationResource is an address of an IPAM segment kept for a name (and a MAC).
type reservationResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &reservationResource{}
	_ resource.ResourceWithValidateConfig = &reservationResource{}
)

type reservationModel struct {
	ID      types.String `tfsdk:"id"`
	Segment types.String `tfsdk:"segment"`
	IP      types.String `tfsdk:"ip"`
	Name    types.String `tfsdk:"name"`
	MAC     types.String `tfsdk:"mac"`
}

func (r *reservationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ipam_reservation"
}

func (r *reservationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An address of an IPAM segment kept for a name — a static server — and, with its MAC, " +
			"for the guest's adapter that holds it. Needs the licence's function «IPAM».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "`seg-a/10.250.0.50`."},
			"segment": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The IPAM segment."},
			"ip": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "An IPv4 address of the segment (not its gateway)."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Latin letters, digits, `.`, `_`, `-`; up to 63.",
				Validators: []validator.String{stringvalidator.RegexMatches(reservationNameRE,
					"must be Latin letters, digits, ., _ and - (up to 63), a letter or a digit first")}},
			"mac": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "The adapter's MAC, in lower case: `bc:24:11:aa:bb:cc`.",
				Validators: []validator.String{stringvalidator.RegexMatches(macRE,
					"must be six pairs of lower-case hex digits joined by «:»")}},
		},
	}
}

func (r *reservationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var ip types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("ip"), &ip)...)
	if !ip.IsNull() && !ip.IsUnknown() {
		if a := net.ParseIP(ip.ValueString()); a == nil || a.To4() == nil || a.String() != ip.ValueString() {
			resp.Diagnostics.AddAttributeError(path.Root("ip"), "Not an IPv4 address",
				ip.ValueString()+": an IPv4 address as 10.250.0.50 is expected.")
		}
	}
}

func (v *ipamView) reservation(seg, ip string) map[string]any {
	s := v.segment(seg)
	if s == nil {
		return nil
	}
	rs, _ := s["reservations"].([]any)
	for _, x := range rs {
		if r, ok := x.(map[string]any); ok && asString(r["ip"]) == ip {
			return r
		}
	}
	return nil
}

func (r *reservationResource) read(ctx context.Context, m *reservationModel, p private, diags *diag.Diagnostics) bool {
	v, err := readIPAM(ctx, r.c)
	if err != nil {
		fail(diags, "Cannot read the IPAM", err)
		return true
	}
	res := v.reservation(m.Segment.ValueString(), m.IP.ValueString())
	if res == nil {
		return false
	}
	m.ID = types.StringValue(m.Segment.ValueString() + "/" + m.IP.ValueString())
	m.Name, m.MAC = types.StringValue(asString(res["name"])), strOrNull(asString(res["mac"]))
	keepETag(ctx, p, settingsTag(res, reservationKeys...), diags)
	return true
}

func (r *reservationResource) now(seg, ip string) func(*ipamView) string {
	return func(v *ipamView) string { return settingsTag(v.reservation(seg, ip), reservationKeys...) }
}

func (r *reservationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m reservationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	seg, ip := m.Segment.ValueString(), m.IP.ValueString()
	body := map[string]any{"ip": ip, "name": m.Name.ValueString()}
	if !m.MAC.IsNull() {
		body["mac"] = m.MAC.ValueString()
	}
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot reserve the address", "", false, r.now(seg, ip),
		func(v *ipamView) error {
			if v.reservation(seg, ip) != nil {
				return errors.New("the address is reserved: import it (terraform import <address> " + seg + "/" + ip + ")")
			}
			_, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: ipamSegmentPath(seg, "reservations"),
				Body: body, IfMatch: v.Digest})
			return err
		})
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *reservationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m reservationModel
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

// Update has nothing to do: every attribute replaces the reservation.
func (r *reservationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("A reservation is not changed", "Every attribute of a reservation replaces it.")
}

func (r *reservationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m reservationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	seg, ip := m.Segment.ValueString(), m.IP.ValueString()
	r.ipamChange(ctx, &resp.Diagnostics, "Cannot free the address", etagOf(ctx, req.Private), false, r.now(seg, ip),
		func(v *ipamView) error {
			if v.reservation(seg, ip) == nil {
				return nil
			}
			_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: ipamSegmentPath(seg, "reservations", ip),
				IfMatch: v.Digest})
			return err
		})
}

func (r *reservationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	seg, ip, ok := strings.Cut(req.ID, "/")
	if !ok || seg == "" || ip == "" {
		resp.Diagnostics.AddError("Bad import id", "«segment/10.250.0.50» is expected")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("segment"), seg)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ip"), ip)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
