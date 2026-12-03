// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &nodeNetResource{base: needing("objects.etag")} })
}

// nodeNetResource is a bridge, a bond or a VLAN of a node, changed in EVI's pending network of the node and applied
// with the dead man's switch: the node goes back to its previous network by itself unless the change is confirmed.
type nodeNetResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &nodeNetResource{}
	_ resource.ResourceWithValidateConfig = &nodeNetResource{}
	_ resource.ResourceWithModifyPlan     = &nodeNetResource{}
)

var (
	ifaceRE      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,14}$`)
	dottedVLANRE = regexp.MustCompile(`^(.+)\.(\d{1,4})$`)
	vidsRE       = regexp.MustCompile(`^[0-9]{1,4}(-[0-9]{1,4})?( [0-9]{1,4}(-[0-9]{1,4})?)*$`)
	bondModes    = []string{"active-backup", "802.3ad", "balance-xor", "balance-rr", "broadcast", "balance-tlb",
		"balance-alb"}
)

type nodeNetModel struct {
	ID                 types.String `tfsdk:"id"`
	Node               types.String `tfsdk:"node"`
	Iface              types.String `tfsdk:"iface"`
	Type               types.String `tfsdk:"type"`
	CIDR               types.String `tfsdk:"cidr"`
	Gateway            types.String `tfsdk:"gateway"`
	MTU                types.Int64  `tfsdk:"mtu"`
	BridgePorts        types.Set    `tfsdk:"bridge_ports"`
	BridgeVLANAware    types.Bool   `tfsdk:"bridge_vlan_aware"`
	BridgeVIDs         types.String `tfsdk:"bridge_vids"`
	Slaves             types.Set    `tfsdk:"slaves"`
	BondMode           types.String `tfsdk:"bond_mode"`
	BondXmitHashPolicy types.String `tfsdk:"bond_xmit_hash_policy"`
	BondPrimary        types.String `tfsdk:"bond_primary"`
	VLANRawDevice      types.String `tfsdk:"vlan_raw_device"`
	VLANID             types.Int64  `tfsdk:"vlan_id"`
	Comments           types.String `tfsdk:"comments"`
	Autostart          types.Bool   `tfsdk:"autostart"`
	Pending            types.Bool   `tfsdk:"pending"`
}

func (r *nodeNetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_network"
}

func (r *nodeNetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	ifaces := setvalidator.ValueStringsAre(stringvalidator.RegexMatches(ifaceRE, "must be an interface's name"))
	resp.Schema = schema.Schema{
		MarkdownDescription: "A bridge, a bond or a VLAN of a node. Each change is made in the node's pending " +
			"network and applied with automatic rollback (the node goes back to its previous network by itself " +
			"unless it still answers and its cluster sees it), one apply of a node at a time; an apply applies " +
			"every change waiting on the node. What the configuration leaves out is removed from the interface. " +
			"The node's management interface keeps its address (it changes with the site's seed only). Each change " +
			"carries the ETag read.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`evi01/vmbr1`."},
			"node": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The node: `evi01`."},
			"iface": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "`vmbr1`, `bond0`, `vmbr1.20` (a VLAN on vmbr1), `vlan20`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(ifaceRE, "must be an interface's name")}},
			"type": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "`bridge`, `bond` or `vlan`.",
				Validators:          []validator.String{stringvalidator.OneOf("bridge", "bond", "vlan")}},
			"cidr": schema.StringAttribute{Optional: true, MarkdownDescription: "Its IPv4 address: `10.30.0.11/24`."},
			"gateway": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The node's gateway, in the subnet of `cidr` (one interface of a node has it)."},
			"mtu": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its MTU (576–9216); left out — the default.", Validators: []validator.Int64{int64validator.Between(576, 9216)}},
			"bridge_ports": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "A bridge's ports; left out — a bridge without ports.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1), ifaces}},
			"bridge_vlan_aware": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "A bridge aware of VLANs."},
			"bridge_vids": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The VLANs of an aware bridge: `2-4094`, `10 20 30-40`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(vidsRE, "must be VLANs: 10 20 30-40")}},
			"slaves": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "A bond's ports.", Validators: []validator.Set{setvalidator.SizeAtLeast(1), ifaces}},
			"bond_mode": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "A bond's mode: `active-backup` (left out), `802.3ad`, `balance-xor`, …",
				Validators:          []validator.String{stringvalidator.OneOf(bondModes...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"bond_xmit_hash_policy": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "The hash policy of a bond in `802.3ad` or `balance-xor`: `layer2`, `layer2+3`, " +
					"`layer3+4` (left out).",
				Validators:    []validator.String{stringvalidator.OneOf("layer2", "layer2+3", "layer3+4")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"bond_primary": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The primary port of a bond in `active-backup`, one of its `slaves`."},
			"vlan_raw_device": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "The interface a VLAN named like `vlan20` is on (a VLAN named `vmbr1.20` takes " +
					"it from its name).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"vlan_id": optInt("The tag of a VLAN named like `vlan20` (a VLAN named `vmbr1.20` takes it from its name).",
				int64validator.Between(1, 4094)),
			"comments": schema.StringAttribute{Optional: true, MarkdownDescription: "A comment, one line.", Validators: []validator.String{
				stringvalidator.LengthBetween(1, 300), stringvalidator.RegexMatches(oneLineRE, "must be one line")}},
			"autostart": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Brought up with the node (default)."},
			"pending": schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{settled{}},
				MarkdownDescription: "Changes wait on the node to be applied (an apply that failed and was rolled " +
					"back, or one made in the console and not applied): the next apply applies them — every change " +
					"waiting on the node."},
		},
	}
}

// dotted is a VLAN named after its interface and tag: `vmbr1.20` → vmbr1, 20.
func dotted(iface string) (string, int64, bool) {
	m := dottedVLANRE.FindStringSubmatch(iface)
	if m == nil {
		return "", 0, false
	}
	tag, _ := strconv.ParseInt(m[2], 10, 64)
	return m[1], tag, true
}

func (r *nodeNetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var m nodeNetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	bad := func(attr, title, detail string) { resp.Diagnostics.AddAttributeError(path.Root(attr), title, detail) }
	var prefix netip.Prefix
	if known(m.CIDR) {
		p, err := netip.ParsePrefix(m.CIDR.ValueString())
		if err != nil || !p.Addr().Is4() {
			bad("cidr", "Not an address", "cidr is an IPv4 address with its prefix: 10.30.0.11/24")
		}
		prefix = p
	}
	if known(m.Gateway) {
		gw, err := netip.ParseAddr(m.Gateway.ValueString())
		switch {
		case m.CIDR.IsNull():
			bad("gateway", "A gateway without an address", "gateway needs cidr: the gateway is in its subnet")
		case err != nil || !gw.Is4():
			bad("gateway", "Not an address", "gateway is an IPv4 address")
		case prefix.IsValid() && !prefix.Masked().Contains(gw):
			bad("gateway", "A gateway out of the subnet", "gateway must be in the subnet of cidr")
		}
	}
	if !known(m.Type) {
		return
	}
	typ := m.Type.ValueString()
	only := func(attr, of string, set bool) {
		if set && typ != of {
			bad(attr, "Not of this type", fmt.Sprintf("%s is of an interface of type %q", attr, of))
		}
	}
	only("bridge_ports", "bridge", !m.BridgePorts.IsNull())
	only("bridge_vlan_aware", "bridge", known(m.BridgeVLANAware) && m.BridgeVLANAware.ValueBool())
	only("bridge_vids", "bridge", !m.BridgeVIDs.IsNull())
	only("slaves", "bond", !m.Slaves.IsNull())
	only("bond_mode", "bond", !m.BondMode.IsNull())
	only("bond_xmit_hash_policy", "bond", !m.BondXmitHashPolicy.IsNull())
	only("bond_primary", "bond", !m.BondPrimary.IsNull())
	only("vlan_raw_device", "vlan", !m.VLANRawDevice.IsNull())
	only("vlan_id", "vlan", !m.VLANID.IsNull())
	if typ == "bond" {
		if m.Slaves.IsNull() {
			bad("slaves", "A bond without ports", `type "bond" needs slaves`)
		}
		mode := "active-backup"
		if known(m.BondMode) {
			mode = m.BondMode.ValueString()
		}
		if !m.BondXmitHashPolicy.IsNull() && known(m.BondMode) && mode != "802.3ad" && mode != "balance-xor" {
			bad("bond_xmit_hash_policy", "Not of this mode", `bond_xmit_hash_policy is of a bond in "802.3ad" or "balance-xor"`)
		}
		if known(m.BondPrimary) && known(m.BondMode) && mode != "active-backup" {
			bad("bond_primary", "Not of this mode", `bond_primary is of a bond in "active-backup"`)
		}
		if known(m.BondPrimary) && known(m.Slaves) && !slices.Contains(stringsOf(ctx, m.Slaves, &resp.Diagnostics),
			m.BondPrimary.ValueString()) {
			bad("bond_primary", "Not a port of the bond", "bond_primary must be one of slaves")
		}
	}
	if typ == "vlan" && known(m.Iface) {
		if _, _, ok := dotted(m.Iface.ValueString()); ok {
			if !m.VLANRawDevice.IsNull() || !m.VLANID.IsNull() {
				bad("iface", "Given twice", "a VLAN named «interface.tag» takes vlan_raw_device and vlan_id from its "+
					"name: leave them out")
			}
		} else if m.VLANRawDevice.IsNull() || m.VLANID.IsNull() {
			bad("iface", "A VLAN without its interface", `a VLAN named like "vlan20" needs vlan_raw_device and vlan_id`)
		}
	}
}

// ModifyPlan: the capability at plan; a bond's hash policy follows its mode when the configuration leaves it out.
func (r *nodeNetResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.planNeeds(ctx, req, resp)
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var was, want, conf nodeNetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &want)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &conf)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if conf.BondXmitHashPolicy.IsNull() && !want.BondMode.Equal(was.BondMode) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("bond_xmit_hash_policy"), types.StringUnknown())...)
	}
}

// nodeNet is a node's network as GET /nodes/{node}/network shows it.
type nodeNet struct {
	Ifaces []map[string]any `json:"ifaces"`
	Net    struct {
		Pending *bool `json:"pending"`
	} `json:"net"`
	Pending bool   `json:"pending"`
	Error   string `json:"error"`
}

// waiting: changes wait on the node — its own record says so; when the node cannot say, an interface not up yet.
func (n *nodeNet) waiting() bool {
	if n.Net.Pending != nil {
		return *n.Net.Pending
	}
	return n.Pending
}

func (n *nodeNet) row(iface string) map[string]any {
	if i := slices.IndexFunc(n.Ifaces, func(r map[string]any) bool { return asString(r["iface"]) == iface }); i >= 0 {
		return n.Ifaces[i]
	}
	return nil
}

func (r *nodeNetResource) network(ctx context.Context, node string) (*nodeNet, error) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/nodes/" + url.PathEscape(node) + "/network"})
	if err != nil {
		return nil, err
	}
	var n nodeNet
	if err := resp.JSON(&n); err != nil {
		return nil, err
	}
	return &n, nil
}

// rowOf is a row's setting by either of EVI's names (`vlan-raw-device`, `vlan_raw_device`).
func rowOf(row map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := row[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func (m *nodeNetModel) fill(ctx context.Context, n *nodeNet, row map[string]any, diags *diag.Diagnostics) {
	m.ID = types.StringValue(m.Node.ValueString() + "/" + m.Iface.ValueString())
	m.Type = types.StringValue(asString(row["type"]))
	m.CIDR, m.Gateway = strOrNull(asString(row["cidr"])), strOrNull(asString(row["gateway"]))
	m.MTU = asInt64(row["mtu"])
	m.BridgePorts = setOrNull(ctx, strings.Fields(asString(row["bridge_ports"])), diags)
	m.BridgeVLANAware = types.BoolValue(truthy(row["bridge_vlan_aware"]))
	m.BridgeVIDs = strOrNull(asString(row["bridge_vids"]))
	m.Slaves = setOrNull(ctx, strings.Fields(asString(row["slaves"])), diags)
	m.BondMode = strOrNull(asString(row["bond_mode"]))
	m.BondXmitHashPolicy = strOrNull(asString(rowOf(row, "bond_xmit_hash_policy", "bond-xmit-hash-policy")))
	m.BondPrimary = strOrNull(asString(rowOf(row, "bond-primary", "bond_primary")))
	m.VLANRawDevice = strOrNull(asString(rowOf(row, "vlan-raw-device", "vlan_raw_device")))
	m.VLANID = asInt64(rowOf(row, "vlan-id", "vlan_id"))
	if dev, tag, ok := dotted(m.Iface.ValueString()); ok && m.Type.ValueString() == "vlan" {
		m.VLANRawDevice, m.VLANID = types.StringValue(dev), types.Int64Value(tag)
	}
	m.Comments = strOrNull(strings.TrimSpace(asString(row["comments"]))) // EVI keeps a comment's line break
	m.Autostart = types.BoolValue(truthy(row["autostart"]))
	m.Pending = types.BoolValue(n.waiting())
}

// read is the interface as the node's pending network has it: false — not there.
func (r *nodeNetResource) read(ctx context.Context, m *nodeNetModel, p private, diags *diag.Diagnostics) bool {
	n, err := r.network(ctx, m.Node.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the node's network", err)
		return true
	}
	row := n.row(m.Iface.ValueString())
	if row == nil {
		return false
	}
	m.fill(ctx, n, row, diags)
	keepETag(ctx, p, asString(row["etag"]), diags)
	return true
}

// body is the whole interface, as its PUT takes it (what it leaves out is removed).
func (r *nodeNetResource) body(ctx context.Context, m nodeNetModel, create bool, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"type": m.Type.ValueString(), "existing": !create, "autostart": m.Autostart.ValueBool()}
	for k, v := range map[string]types.String{"cidr": m.CIDR, "gateway": m.Gateway, "comments": m.Comments} {
		if known(v) {
			b[k] = v.ValueString()
		}
	}
	if known(m.MTU) {
		b["mtu"] = m.MTU.ValueInt64()
	}
	joined := func(s types.Set) string {
		out := stringsOf(ctx, s, diags)
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	switch m.Type.ValueString() {
	case "bridge":
		b["bridge_ports"] = joined(m.BridgePorts)
		b["bridge_vlan_aware"] = m.BridgeVLANAware.ValueBool()
		if known(m.BridgeVIDs) {
			b["bridge_vids"] = m.BridgeVIDs.ValueString()
		}
	case "bond":
		b["slaves"] = joined(m.Slaves)
		for k, v := range map[string]types.String{"bond_mode": m.BondMode, "bond_xmit_hash_policy": m.BondXmitHashPolicy,
			"bond_primary": m.BondPrimary} {
			if known(v) {
				b[k] = v.ValueString()
			}
		}
	case "vlan":
		if _, _, ok := dotted(m.Iface.ValueString()); !ok {
			b["vlan_raw_device"], b["vlan_id"] = m.VLANRawDevice.ValueString(), m.VLANID.ValueInt64()
		}
	}
	return b
}

func (r *nodeNetResource) ifacePath(m nodeNetModel) string {
	return "/nodes/" + url.PathEscape(m.Node.ValueString()) + "/network/" + url.PathEscape(m.Iface.ValueString())
}

// apply applies what waits on the node with automatic rollback — when anything waits (an apply of nothing fails).
func (r *nodeNetResource) apply(ctx context.Context, node string, diags *diag.Diagnostics) {
	if n, err := r.network(ctx, node); err == nil && n.Net.Pending != nil && !*n.Net.Pending {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "POST",
		Path: "/nodes/" + url.PathEscape(node) + "/network/apply", Body: map[string]any{}}); err != nil {
		fail(diags, "The change is saved on the node, its apply failed (the node keeps or got back its previous "+
			"network; the change waits there and the next apply applies it)", err)
	}
}

// change makes a change of the node's network and applies it, one apply of a node at a time in the provider.
func (r *nodeNetResource) change(ctx context.Context, node string, diags *diag.Diagnostics, what string,
	req client.Request) bool {
	release, err := hold(ctx, "node:"+node)
	if err != nil {
		diags.AddError(what, err.Error())
		return false
	}
	defer release()
	if _, _, err := r.c.Change(ctx, req); err != nil {
		if req.Method == "DELETE" && client.IsNotFound(err) {
			return true
		}
		fail(diags, what, err)
		return false
	}
	r.apply(ctx, node, diags)
	return true
}

func (r *nodeNetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m nodeNetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The interface exists",
				"Import it: terraform import <address> "+m.Node.ValueString()+"/"+m.Iface.ValueString())
		}
		return
	}
	body := r.body(ctx, m, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.change(ctx, m.Node.ValueString(), &resp.Diagnostics, "Cannot make the interface",
		client.Request{Method: "PUT", Path: r.ifacePath(m), Body: body}) {
		return
	}
	got := m
	if r.read(ctx, &got, resp.Private, &resp.Diagnostics) && !got.ID.IsNull() {
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *nodeNetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m nodeNetModel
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

func (r *nodeNetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m nodeNetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := r.body(ctx, m, false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.change(ctx, m.Node.ValueString(), &resp.Diagnostics,
		"Cannot change the interface", client.Request{Method: "PUT", Path: r.ifacePath(m), Body: body,
			IfMatch: etagOf(ctx, req.Private)}) {
		return
	}
	got := m
	if r.read(ctx, &got, resp.Private, &resp.Diagnostics) && !got.ID.IsNull() {
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *nodeNetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m nodeNetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.change(ctx, m.Node.ValueString(), &resp.Diagnostics, "Cannot delete the interface",
		client.Request{Method: "DELETE", Path: r.ifacePath(m), IfMatch: etagOf(ctx, req.Private)})
}

func (r *nodeNetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	node, iface, err := split2(req.ID, "«node/iface»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("node"), node)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("iface"), iface)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
