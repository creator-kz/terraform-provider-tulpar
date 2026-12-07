// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "provision_servers", desc: "The servers that announced themselves over the " +
			"network (PXE) or were read from their BMC, with where they are — the ones a `tulpar_provision_server` " +
			"approves." + provisionNeeds,
			path: "/provision/servers", need: "provision", items: "servers",
			args: []arg{{name: "state", desc: "Only the servers in this state: `discovered`, `approved`, " +
				"`installing`, `installed`, `joining`, `burnin`, `ready`, `failed`, `rejected`."}},
			fields: []field{
				{name: "id", typ: str, desc: "The server's id."},
				{name: "state", typ: str, desc: "Where it is."},
				{name: "serial", typ: str, desc: "Its serial number."},
				{name: "macs", typ: types.ListType{ElemType: types.StringType}, desc: "Its MAC addresses."},
				{name: "uuid", typ: str, desc: "Its system UUID."},
				{name: "manufacturer", typ: str, desc: "Its maker."},
				{name: "product", typ: str, desc: "Its model."},
				{name: "bmc", typ: str, desc: "The BMC it was read from."},
				{name: "node", typ: str, desc: "The node it is approved as."},
				{name: "ip", typ: str, desc: "The node's address."},
				{name: "cluster", typ: str, desc: "The node's cluster."},
				{name: "site", typ: str, desc: "The node's site."},
				{name: "key_confirmed", typ: boo, desc: "A person confirmed its SSH key from its own screen."}}}),
		func() datasource.DataSource { return &fabricDataSource{} },
		func() datasource.DataSource { return &controllersDataSource{} },
	)
}

// --- tulpar_fabric -------------------------------------------------------------------------------------------------

// fabricDataSource is the EVPN-VXLAN fabric of a cluster as its nodes report it, beside what the seed says.
type fabricDataSource struct{ c *client.Client }

var (
	fabricNodeType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType,
		"site": types.StringType, "loopback": types.StringType, "exit": types.BoolType, "report": types.StringType,
		"wg_up": types.Int64Type, "wg_total": types.Int64Type, "bgp_up": types.Int64Type, "bgp_total": types.Int64Type,
		"severity": types.StringType, "problems": types.ListType{ElemType: types.StringType}}}
	fabricTunnelType = types.ObjectType{AttrTypes: map[string]attr.Type{"src": types.StringType,
		"node": types.StringType, "endpoint": types.StringType, "state": types.StringType, "up": types.BoolType}}
	fabricSessionType = types.ObjectType{AttrTypes: map[string]attr.Type{"src": types.StringType,
		"peer": types.StringType, "peer_node": types.StringType, "state": types.StringType,
		"established": types.BoolType}}
	fabricVNetType = types.ObjectType{AttrTypes: map[string]attr.Type{"vni": types.Int64Type,
		"type": types.StringType, "id": types.StringType, "cidr": types.StringType, "gateway": types.StringType,
		"missing_on": types.ListType{ElemType: types.StringType}, "problem": types.BoolType}}
)

func (d *fabricDataSource) Metadata(_ context.Context, req datasource.MetadataRequest,
	resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_fabric"
}

func nested(desc string, attrs map[string]schema.Attribute) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: desc,
		NestedObject: schema.NestedAttributeObject{Attributes: attrs}}
}

func cStr(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
}
func cInt(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
}
func cBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
}
func cStrs(desc string) schema.ListAttribute {
	return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
}

func (d *fabricDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The EVPN-VXLAN fabric of a cluster as its nodes report it (fabric.json, every 2 " +
			"minutes) beside what the seed says: the nodes and their tunnels and BGP sessions, the VNets and their " +
			"VNIs, the problems the page «Network fabric» shows. No WireGuard key is ever in it. SDN is applied " +
			"again by `POST /api/v1/fabric/apply` (a platform job); its checks are the component's. Needs Tulpar " +
			"1.36.0+ and the licence's function «fabric».",
		Attributes: map[string]schema.Attribute{
			"id": cStr("`fabric/<cluster>`."),
			"cluster": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "The cluster (the controller's cluster — leave it out)."},
			"configured": cBool("The seed describes the fabric."),
			"reporting":  cBool("A node reports the fabric of Tulpar on it."),
			"protocol":   cStr("The underlay: `wireguard`, `openfabric` or `ospf`."),
			"problems":   cInt("Nodes with a problem."),
			"critical":   cInt("Nodes cut off from the fabric."),
			"nodes": nested("The cluster's nodes.", map[string]schema.Attribute{
				"name": cStr("The node."), "site": cStr("Its site."), "loopback": cStr("Its loopback address."),
				"exit":   cBool("An exit node."),
				"report": cStr("Its report: `ok`, `stale` or `missing`."),
				"wg_up":  cInt("WireGuard tunnels up."), "wg_total": cInt("Its WireGuard tunnels."),
				"bgp_up": cInt("BGP sessions established."), "bgp_total": cInt("Its BGP sessions."),
				"severity": cStr("`warning`, `critical` or none."), "problems": cStrs("What is wrong.")}),
			"tunnels": nested("WireGuard tunnels, the failing first.", map[string]schema.Attribute{
				"src": cStr("The node."), "node": cStr("The peer."), "endpoint": cStr("The peer's endpoint."),
				"state": cStr("`up`, `stale`, `never` or `unknown`."), "up": cBool("Its handshake is fresh.")}),
			"sessions": nested("BGP EVPN sessions, the failing first.", map[string]schema.Attribute{
				"src": cStr("The node."), "peer": cStr("The peer's address."), "peer_node": cStr("The peer."),
				"state": cStr("The session's state."), "established": cBool("Established.")}),
			"vnets": nested("The VNets and VNIs.", map[string]schema.Attribute{
				"vni": cInt("The VNI."), "type": cStr("`L2` or `L3`."), "id": cStr("The VNet."),
				"cidr": cStr("Its network."), "gateway": cStr("Its gateway."),
				"missing_on": cStrs("Nodes that lack it."), "problem": cBool("A node lacks it.")}),
		},
	}
}

func (d *fabricDataSource) Configure(_ context.Context, req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

type fabricAnswer struct {
	Cluster    *string `json:"cluster"`
	Configured bool    `json:"configured"`
	Reporting  bool    `json:"reporting"`
	Protocol   *string `json:"protocol"`
	Problems   int64   `json:"problems"`
	Critical   int64   `json:"critical"`
	Nodes      []struct {
		Name     string   `json:"name"`
		Site     *string  `json:"site"`
		Loopback *string  `json:"loopback"`
		Exit     *bool    `json:"exit"`
		Report   *string  `json:"report"`
		WgUp     int64    `json:"wg_up"`
		WgTotal  int64    `json:"wg_total"`
		BgpUp    int64    `json:"bgp_up"`
		BgpTotal int64    `json:"bgp_total"`
		Severity *string  `json:"severity"`
		Problems []string `json:"problems"`
	} `json:"nodes"`
	Tunnels []struct {
		Src      string  `json:"src"`
		Node     *string `json:"node"`
		Endpoint *string `json:"endpoint"`
		State    *string `json:"state"`
		Up       bool    `json:"up"`
	} `json:"tunnels"`
	Sessions []struct {
		Src         string  `json:"src"`
		Peer        *string `json:"peer"`
		PeerNode    *string `json:"peer_node"`
		State       *string `json:"state"`
		Established bool    `json:"established"`
	} `json:"sessions"`
	VNets []struct {
		VNI       *int64   `json:"vni"`
		Type      *string  `json:"type"`
		ID        *string  `json:"id"`
		CIDR      *string  `json:"cidr"`
		Gateway   *string  `json:"gateway"`
		MissingOn []string `json:"missing_on"`
		Problem   bool     `json:"problem"`
	} `json:"vnets"`
}

func strList(in []string, diags *diag.Diagnostics) attr.Value {
	vals := make([]attr.Value, 0, len(in))
	for _, s := range in {
		vals = append(vals, types.StringValue(s))
	}
	l, d := types.ListValue(types.StringType, vals)
	diags.Append(d...)
	return l
}

func objects(typ types.ObjectType, rows []map[string]attr.Value, diags *diag.Diagnostics) types.List {
	vals := make([]attr.Value, 0, len(rows))
	for _, r := range rows {
		o, d := types.ObjectValue(typ.AttrTypes, r)
		diags.Append(d...)
		vals = append(vals, o)
	}
	l, d := types.ListValue(typ, vals)
	diags.Append(d...)
	return l
}

func (d *fabricDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if err := d.c.Need(ctx, "fabric"); err != nil {
		resp.Diagnostics.AddError("The site cannot do this", err.Error())
		return
	}
	var cluster types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("cluster"), &cluster)...)
	rq := client.Request{Path: "/fabric"}
	if known(cluster) {
		rq.Query = map[string][]string{"cluster": {cluster.ValueString()}}
	}
	r, err := d.c.Do(ctx, rq)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the fabric", err.Error())
		return
	}
	var got fabricAnswer
	if err := r.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the fabric", err.Error())
		return
	}
	diags := &resp.Diagnostics
	var nodes, tunnels, sessions, vnets []map[string]attr.Value
	for _, n := range got.Nodes {
		nodes = append(nodes, map[string]attr.Value{"name": types.StringValue(n.Name),
			"site": types.StringPointerValue(n.Site), "loopback": types.StringPointerValue(n.Loopback),
			"exit": types.BoolPointerValue(n.Exit), "report": types.StringPointerValue(n.Report),
			"wg_up": types.Int64Value(n.WgUp), "wg_total": types.Int64Value(n.WgTotal),
			"bgp_up": types.Int64Value(n.BgpUp), "bgp_total": types.Int64Value(n.BgpTotal),
			"severity": types.StringPointerValue(n.Severity), "problems": strList(n.Problems, diags)})
	}
	for _, t := range got.Tunnels {
		tunnels = append(tunnels, map[string]attr.Value{"src": types.StringValue(t.Src),
			"node": types.StringPointerValue(t.Node), "endpoint": types.StringPointerValue(t.Endpoint),
			"state": types.StringPointerValue(t.State), "up": types.BoolValue(t.Up)})
	}
	for _, s := range got.Sessions {
		sessions = append(sessions, map[string]attr.Value{"src": types.StringValue(s.Src),
			"peer": types.StringPointerValue(s.Peer), "peer_node": types.StringPointerValue(s.PeerNode),
			"state": types.StringPointerValue(s.State), "established": types.BoolValue(s.Established)})
	}
	for _, v := range got.VNets {
		vnets = append(vnets, map[string]attr.Value{"vni": types.Int64PointerValue(v.VNI),
			"type": types.StringPointerValue(v.Type), "id": types.StringPointerValue(v.ID),
			"cidr": types.StringPointerValue(v.CIDR), "gateway": types.StringPointerValue(v.Gateway),
			"missing_on": strList(v.MissingOn, diags), "problem": types.BoolValue(v.Problem)})
	}
	st := &resp.State
	set := func(name string, v any) { diags.Append(st.SetAttribute(ctx, path.Root(name), v)...) }
	set("id", types.StringValue("fabric/"+deref(got.Cluster)))
	set("cluster", types.StringPointerValue(got.Cluster))
	set("configured", types.BoolValue(got.Configured))
	set("reporting", types.BoolValue(got.Reporting))
	set("protocol", types.StringPointerValue(got.Protocol))
	set("problems", types.Int64Value(got.Problems))
	set("critical", types.Int64Value(got.Critical))
	set("nodes", objects(fabricNodeType, nodes, diags))
	set("tunnels", objects(fabricTunnelType, tunnels, diags))
	set("sessions", objects(fabricSessionType, sessions, diags))
	set("vnets", objects(fabricVNetType, vnets, diags))
}

// --- tulpar_controllers --------------------------------------------------------------------------------------------

// controllersDataSource is the multi-controller as the election and the replica see it.
type controllersDataSource struct{ c *client.Client }

var controllerRowType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType,
	"role": types.StringType, "age": types.Int64Type, "fresh": types.BoolType, "error": types.StringType}}

func (d *controllersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest,
	resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_controllers"
}

func (d *controllersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest,
	resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The multi-controller as the election and the replica see it: the active node, the " +
			"epoch, each candidate's role and the age of its replica. The role is handed over by " +
			"`POST /api/v1/controllers/handover` (to a standby with a fresh replica; the console is away about a " +
			"minute). Needs Tulpar 1.36.0+ (the commercial edition).",
		Attributes: map[string]schema.Attribute{
			"id":      cStr("`controllers`."),
			"enabled": cBool("The multi-controller is on (`controller_ha`)."),
			"active":  cStr("The active node."),
			"epoch":   cInt("The epoch: one more at each change of the role."),
			"address": cStr("The console's floating address."),
			"rows": nested("The candidates.", map[string]schema.Attribute{
				"name": cStr("The node."), "role": cStr("`active` or `standby`."),
				"age":   cInt("The age of its replica, seconds (none — no replica of this epoch)."),
				"fresh": cBool("Its replica is fresh: it may take the role."),
				"error": cStr("Why its replica fails.")}),
		},
	}
}

func (d *controllersDataSource) Configure(_ context.Context, req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *controllersDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if err := d.c.Need(ctx, "controllers"); err != nil {
		resp.Diagnostics.AddError("The site cannot do this", err.Error())
		return
	}
	r, err := d.c.Do(ctx, client.Request{Path: "/controllers"})
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the controllers", err.Error())
		return
	}
	var got struct {
		Enabled bool    `json:"enabled"`
		Active  *string `json:"active"`
		Epoch   int64   `json:"epoch"`
		Address *string `json:"address"`
		Rows    []struct {
			Name  string  `json:"name"`
			Role  string  `json:"role"`
			Age   *int64  `json:"age"`
			Fresh bool    `json:"fresh"`
			Error *string `json:"error"`
		} `json:"rows"`
	}
	if err := r.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the controllers", err.Error())
		return
	}
	diags := &resp.Diagnostics
	var rows []map[string]attr.Value
	for _, x := range got.Rows {
		rows = append(rows, map[string]attr.Value{"name": types.StringValue(x.Name), "role": types.StringValue(x.Role),
			"age": types.Int64PointerValue(x.Age), "fresh": types.BoolValue(x.Fresh),
			"error": types.StringPointerValue(x.Error)})
	}
	st := &resp.State
	set := func(name string, v any) { diags.Append(st.SetAttribute(ctx, path.Root(name), v)...) }
	set("id", types.StringValue("controllers"))
	set("enabled", types.BoolValue(got.Enabled))
	set("active", types.StringPointerValue(got.Active))
	set("epoch", types.Int64Value(got.Epoch))
	set("address", types.StringPointerValue(got.Address))
	set("rows", objects(controllerRowType, rows, diags))
}
