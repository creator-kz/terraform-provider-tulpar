// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources,
		func() datasource.DataSource { return &oncallDutyDataSource{} },
		func() datasource.DataSource { return &updatesDataSource{} },
	)
}

// --- tulpar_oncall_duty ---------------------------------------------------------------------------------------------

type oncallDutyDataSource struct{ c *client.Client }

type oncallDutyModel struct {
	ID        types.String `tfsdk:"id"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	Primary   types.String `tfsdk:"primary"`
	Secondary types.String `tfsdk:"secondary"`
	Until     types.String `tfsdk:"until"`
	Calendar  types.List   `tfsdk:"calendar"`
	Open      types.List   `tfsdk:"open"`
	Problem   types.String `tfsdk:"problem"`
}

type shiftModel struct {
	From      types.String `tfsdk:"from"`
	To        types.String `tfsdk:"to"`
	Primary   types.String `tfsdk:"primary"`
	Secondary types.String `tfsdk:"secondary"`
}

type pageModel struct {
	Alert    types.String `tfsdk:"alert"`
	Title    types.String `tfsdk:"title"`
	Severity types.String `tfsdk:"severity"`
	Opened   types.String `tfsdk:"opened"`
	AckedBy  types.String `tfsdk:"acked_by"`
	Cycle    types.Int64  `tfsdk:"cycle"`
}

var (
	shiftTypes = map[string]attr.Type{"from": types.StringType, "to": types.StringType, "primary": types.StringType,
		"secondary": types.StringType}
	pageTypes = map[string]attr.Type{"alert": types.StringType, "title": types.StringType, "severity": types.StringType,
		"opened": types.StringType, "acked_by": types.StringType, "cycle": types.Int64Type}
)

func (d *oncallDutyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_oncall_duty"
}

func (d *oncallDutyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Who is on duty now and in the next two weeks, the escalations open — never a phone. " +
			"Rights: «Просмотр» at «/»; the licence's function «дежурство».",
		Attributes: map[string]schema.Attribute{
			"id":        str("`oncall`."),
			"enabled":   schema.BoolAttribute{Computed: true, MarkdownDescription: "The duty works."},
			"primary":   str("Who is on duty now (null — nobody)."),
			"secondary": str("The second on duty now (the next of the rotation)."),
			"until":     str("Until when, RFC 3339."),
			"calendar": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The shifts of the next two weeks.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"from": str("From, RFC 3339."), "to": str("To, RFC 3339."),
					"primary": str("Who is on duty."), "secondary": str("The second on duty."),
				}}},
			"open": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The escalations open.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"alert": str("The alert."), "title": str("Its title."), "severity": str("`critical` or `warning`."),
					"opened": str("Opened, RFC 3339."), "acked_by": str("Who took it (null — nobody yet)."),
					"cycle": schema.Int64Attribute{Computed: true, MarkdownDescription: "The round of the escalation."},
				}}},
			"problem": str("Why the duty's settings cannot be read (null — they can)."),
		},
	}
}

func (d *oncallDutyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func optString(v any) types.String {
	if v == nil {
		return types.StringNull()
	}
	return types.StringValue(asString(v))
}

func (d *oncallDutyDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if err := d.c.Need(ctx, "oncall"); err != nil {
		resp.Diagnostics.AddError("The site cannot do this", err.Error())
		return
	}
	r, err := d.c.Do(ctx, client.Request{Path: "/oncall"})
	var got map[string]any
	if err == nil {
		err = r.JSON(&got)
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the on-call duty", err.Error())
		return
	}
	now, _ := got["now"].(map[string]any)
	shifts := []shiftModel{}
	for _, x := range jsonList(got["calendar"]) {
		s, _ := x.(map[string]any)
		shifts = append(shifts, shiftModel{From: momentOf(s["from"]), To: momentOf(s["to"]),
			Primary: optString(s["primary"]), Secondary: optString(s["secondary"])})
	}
	pages := []pageModel{}
	for _, x := range jsonList(got["open"]) {
		p, _ := x.(map[string]any)
		pages = append(pages, pageModel{Alert: optString(p["alert"]), Title: optString(p["title"]),
			Severity: optString(p["severity"]), Opened: momentOf(p["opened"]), AckedBy: optString(p["acked_by"]),
			Cycle: asInt64(p["cycle"])})
	}
	m := oncallDutyModel{ID: types.StringValue("oncall"), Enabled: types.BoolValue(truthy(got["enabled"])),
		Primary: optString(now["primary"]), Secondary: optString(now["secondary"]), Until: momentOf(now["until"]),
		Calendar: listOfObjects(ctx, shiftTypes, shifts, &resp.Diagnostics),
		Open:     listOfObjects(ctx, pageTypes, pages, &resp.Diagnostics), Problem: optString(got["problem"])}
	if p := asString(got["problem"]); p == "" {
		m.Problem = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// --- tulpar_updates -------------------------------------------------------------------------------------------------

type updatesDataSource struct{ c *client.Client }

type updatesModel struct {
	ID       types.String `tfsdk:"id"`
	Nodes    types.List   `tfsdk:"nodes"`
	Releases types.List   `tfsdk:"releases"`
	Run      types.Object `tfsdk:"run"`
	Warnings types.List   `tfsdk:"warnings"`
}

type nodeReleaseModel struct {
	Node    types.String `tfsdk:"node"`
	Cluster types.String `tfsdk:"cluster"`
	Release types.String `tfsdk:"release"`
	Build   types.String `tfsdk:"build"`
}

type mirrorReleaseModel struct {
	Release types.String `tfsdk:"release"`
	Channel types.String `tfsdk:"channel"`
	Date    types.String `tfsdk:"date"`
	Error   types.String `tfsdk:"error"`
}

type runModel struct {
	Release types.String `tfsdk:"release"`
	State   types.String `tfsdk:"state"`
	Node    types.String `tfsdk:"node"`
	Since   types.String `tfsdk:"since"`
}

var (
	nodeReleaseTypes = map[string]attr.Type{"node": types.StringType, "cluster": types.StringType,
		"release": types.StringType, "build": types.StringType}
	mirrorReleaseTypes = map[string]attr.Type{"release": types.StringType, "channel": types.StringType,
		"date": types.StringType, "error": types.StringType}
	runTypes = map[string]attr.Type{"release": types.StringType, "state": types.StringType, "node": types.StringType,
		"since": types.StringType}
)

func (d *updatesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_updates"
}

func (d *updatesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The releases of the site: each node's, the ones in the site's mirror, the update that " +
			"runs. Rights: «Обновления: просмотр» (updates.read) at «/».",
		Attributes: map[string]schema.Attribute{
			"id": str("`updates`."),
			"nodes": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The nodes and their releases.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"node": str("The node."), "cluster": str("Its cluster."),
					"release": str("Its release (null — not read yet)."), "build": str("Its build."),
				}}},
			"releases": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The releases in the mirror.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"release": str("The release."), "channel": str("Its channel."), "date": str("Its date."),
					"error": str("Why it cannot be installed (null — it can)."),
				}}},
			"run": schema.SingleNestedAttribute{Computed: true,
				MarkdownDescription: "The update that runs or stopped (null — none).",
				Attributes: map[string]schema.Attribute{
					"release": str("The release it installs."), "state": str("Its state."),
					"node": str("The node it is at."), "since": str("Since, RFC 3339."),
				}},
			"warnings": schema.ListAttribute{Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The clusters whose nodes could not be read."},
		},
	}
}

func (d *updatesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *updatesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	r, err := d.c.Do(ctx, client.Request{Path: "/updates"})
	var got map[string]any
	if err == nil {
		err = r.JSON(&got)
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the updates", err.Error())
		return
	}
	nodes := []nodeReleaseModel{}
	for _, x := range jsonList(got["nodes"]) {
		n, _ := x.(map[string]any)
		nodes = append(nodes, nodeReleaseModel{Node: optString(n["node"]), Cluster: optString(n["cluster"]),
			Release: optString(n["release"]), Build: optString(n["build"])})
	}
	releases := []mirrorReleaseModel{}
	for _, x := range jsonList(got["releases"]) {
		n, _ := x.(map[string]any)
		releases = append(releases, mirrorReleaseModel{Release: optString(n["release"]),
			Channel: optString(n["channel"]), Date: optString(n["date"]), Error: optString(n["error"])})
	}
	warnings := []string{}
	for _, w := range jsonList(got["warnings"]) {
		warnings = append(warnings, asString(w))
	}
	run := types.ObjectNull(runTypes)
	if x, ok := got["run"].(map[string]any); ok {
		run = objectOf(ctx, runTypes, runModel{Release: optString(x["release"]), State: optString(x["state"]),
			Node: optString(x["node"]), Since: momentOf(x["since"])}, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, updatesModel{ID: types.StringValue("updates"),
		Nodes:    listOfObjects(ctx, nodeReleaseTypes, nodes, &resp.Diagnostics),
		Releases: listOfObjects(ctx, mirrorReleaseTypes, releases, &resp.Diagnostics), Run: run,
		Warnings: strListOf(ctx, warnings, &resp.Diagnostics)})...)
}
