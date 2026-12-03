// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &drsRuleResource{base: needing("objects.etag")} })
}

// drsRuleResource is a placement rule of a cluster's DRS: VMs together, apart, or on (or off) nodes.
type drsRuleResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &drsRuleResource{}
	_ resource.ResourceWithValidateConfig = &drsRuleResource{}
)

var drsRuleNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`)

type drsRuleModel struct {
	ID       types.String `tfsdk:"id"`
	Cluster  types.String `tfsdk:"cluster"`
	Name     types.String `tfsdk:"name"`
	Type     types.String `tfsdk:"type"`
	Guests   types.Set    `tfsdk:"guests"`
	Nodes    types.Set    `tfsdk:"nodes"`
	Negative types.Bool   `tfsdk:"negative"`
	Policy   types.String `tfsdk:"policy"`
}

func (r *drsRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_drs_rule"
}

func (r *drsRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A placement rule of a cluster's DRS, kept in the site's seed: its VMs `together` on " +
			"one node, `apart` on different nodes, or on its `nodes` (`node`; `negative` — off them). DRS weighs it " +
			"at its next calculation; a rule that contradicts another or that no placement satisfies is refused. " +
			"Each change carries the ETag read.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/keep-apart`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "1–41 characters: lower-case Latin letters, digits, `-` and `_`, a letter or a digit first.",
				Validators: []validator.String{stringvalidator.RegexMatches(drsRuleNameRE,
					"must be 1–41 characters: lower-case Latin letters, digits, - and _, a letter or a digit first")}},
			"type": schema.StringAttribute{Required: true, MarkdownDescription: "`together`, `apart` or `node`.",
				Validators: []validator.String{stringvalidator.OneOf("together", "apart", "node")}},
			"guests": schema.SetAttribute{ElementType: types.Int64Type, Required: true,
				MarkdownDescription: "Its VMs (and containers), by number.",
				Validators: []validator.Set{setvalidator.SizeBetween(1, 4096),
					setvalidator.ValueInt64sAre(int64validator.Between(100, 999999999))}},
			"nodes": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "The nodes of a rule of type `node`.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 64)}},
			"negative": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "A rule of type `node`: off its nodes, not on them."},
			"policy": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("must"),
				MarkdownDescription: "`must` (default) or `should`.",
				Validators:          []validator.String{stringvalidator.OneOf("must", "should")}},
		},
	}
}

func (r *drsRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var m drsRuleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Type) {
		return
	}
	isNode := m.Type.ValueString() == "node"
	if isNode && m.Nodes.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("nodes"), "No nodes", `type "node" needs nodes`)
	}
	if !isNode && !m.Nodes.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("nodes"), "Nodes the rule does not take",
			`nodes are the nodes of a rule of type "node"`)
	}
	if !isNode && known(m.Guests) && len(m.Guests.Elements()) < 2 {
		resp.Diagnostics.AddAttributeError(path.Root("guests"), "One guest",
			fmt.Sprintf("type %q needs two guests or more", m.Type.ValueString()))
	}
	if !isNode && known(m.Negative) && m.Negative.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("negative"), "Negative the rule does not take",
			`negative is of a rule of type "node"`)
	}
}

func (r *drsRuleResource) rulePath(m drsRuleModel) string {
	return "/drs/" + url.PathEscape(m.Cluster.ValueString()) + "/rules/" + url.PathEscape(m.Name.ValueString())
}

// drsState is a cluster's DRS as GET /drs/{cluster} shows it: its settings (with the ETag their PUT takes) and rules.
type drsState struct {
	Settings     map[string]any   `json:"settings"`
	SettingsETag string           `json:"settings_etag"`
	Rules        []map[string]any `json:"rules"`
}

func drsRead(ctx context.Context, c *client.Client, cluster string) (*drsState, error) {
	resp, err := c.Do(ctx, client.Request{Path: "/drs/" + url.PathEscape(cluster)})
	if err != nil {
		return nil, err
	}
	var st drsState
	if err := resp.JSON(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (r *drsRuleResource) read(ctx context.Context, m *drsRuleModel, p private, diags *diag.Diagnostics) bool {
	st, err := drsRead(ctx, r.c, m.Cluster.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the cluster's DRS", err)
		return true
	}
	i := slices.IndexFunc(st.Rules, func(row map[string]any) bool { return asString(row["name"]) == m.Name.ValueString() })
	if i < 0 {
		return false
	}
	row := st.Rules[i]
	var guests []int64
	for _, g := range asList(row["guests"]) {
		if v := asInt64(g); !v.IsNull() {
			guests = append(guests, v.ValueInt64())
		}
	}
	set, d := types.SetValueFrom(ctx, types.Int64Type, guests)
	diags.Append(d...)
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + m.Name.ValueString())
	m.Type, m.Guests = types.StringValue(asString(row["type"])), set
	m.Nodes = setOrNull(ctx, asList(row["nodes"]), diags)
	m.Negative, m.Policy = types.BoolValue(truthy(row["negative"])), types.StringValue(asString(row["policy"]))
	keepETag(ctx, p, asString(row["etag"]), diags)
	return true
}

func (r *drsRuleResource) put(ctx context.Context, m drsRuleModel, etag string, diags *diag.Diagnostics) {
	var guests []int64
	diags.Append(m.Guests.ElementsAs(ctx, &guests, false)...)
	slices.Sort(guests)
	body := map[string]any{"type": m.Type.ValueString(), "guests": guests, "policy": m.Policy.ValueString()}
	if m.Type.ValueString() == "node" {
		nodes := stringsOf(ctx, m.Nodes, diags)
		slices.Sort(nodes)
		body["nodes"], body["negative"] = nodes, m.Negative.ValueBool()
	}
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.rulePath(m), Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the DRS rule", err)
	}
}

func (r *drsRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m drsRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The DRS rule exists",
				fmt.Sprintf("Import it: terraform import <address> %s/%s", m.Cluster.ValueString(), m.Name.ValueString()))
		}
		return
	}
	r.put(ctx, m, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *drsRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m drsRuleModel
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

func (r *drsRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m drsRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *drsRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m drsRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.rulePath(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the DRS rule", err)
	}
}

func (r *drsRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, name, err := split2(req.ID, "«cluster/name»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
