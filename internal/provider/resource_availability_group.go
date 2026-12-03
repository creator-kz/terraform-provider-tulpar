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
	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	resources = append(resources, func() resource.Resource {
		return &availabilityGroupResource{base: needing("objects.etag")}
	})
}

// availabilityGroupResource is an availability group: its members (VMs by number or tag) placed by its policy
// through EVI's HA rules, which Tulpar reconciles with the group.
type availabilityGroupResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &availabilityGroupResource{}
	_ resource.ResourceWithValidateConfig = &availabilityGroupResource{}
)

var (
	agNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	agTagRE  = regexp.MustCompile(`^[a-z0-9_][a-z0-9_+.-]{0,63}$`)
)

type agModel struct {
	ID          types.String `tfsdk:"id"`
	Cluster     types.String `tfsdk:"cluster"`
	Name        types.String `tfsdk:"name"`
	Members     types.Object `tfsdk:"members"`
	Policy      types.String `tfsdk:"policy"`
	Site        types.String `tfsdk:"site"`
	Nodes       types.Set    `tfsdk:"nodes"`
	Strict      types.Bool   `tfsdk:"strict"`
	State       types.String `tfsdk:"state"`
	Description types.String `tfsdk:"description"`
}

type agMembersModel struct {
	VMIDs types.Set `tfsdk:"vmids"`
	Tags  types.Set `tfsdk:"tags"`
}

var agMembersTypes = map[string]attr.Type{"vmids": types.SetType{ElemType: types.Int64Type},
	"tags": types.SetType{ElemType: types.StringType}}

func (r *availabilityGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_availability_group"
}

func (r *availabilityGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An availability group: its members — VMs by number and by tag — placed by its policy " +
			"through EVI's HA rules, which Tulpar reconciles with the group on each change. Its members are put " +
			"under HA by it (give them no `tulpar_ha`) and keep their HA when the group goes. Each change carries " +
			"the ETag read.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/db`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "1–31 characters: a lower-case Latin letter, then letters, digits and `-`.",
				Validators: []validator.String{stringvalidator.RegexMatches(agNameRE,
					"must be 1–31 characters: a lower-case Latin letter, then letters, digits and -")}},
			"members": schema.SingleNestedAttribute{Required: true,
				MarkdownDescription: "Its members: VMs by number, and every VM with one of the tags.",
				Attributes: map[string]schema.Attribute{
					"vmids": schema.SetAttribute{ElementType: types.Int64Type, Optional: true, MarkdownDescription: "VMs by number.", Validators: []validator.Set{
						setvalidator.SizeBetween(1, 512),
						setvalidator.ValueInt64sAre(int64validator.Between(100, 999999999))}},
					"tags": schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "VMs with any of these tags.", Validators: []validator.Set{
						setvalidator.SizeBetween(1, 64), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(
							agTagRE, "must be a VM's tag: lower-case Latin letters, digits, _ + . -"))}},
				}},
			"policy": schema.StringAttribute{Required: true, MarkdownDescription: "`spread_sites`, `spread_zones`, " +
				"`apart` (each on its own node), `together` (on one node), `pin_site` (needs `site`) or `pin_nodes` " +
				"(needs `nodes`).",
				Validators: []validator.String{stringvalidator.OneOf("spread_sites", "spread_zones", "apart",
					"together", "pin_site", "pin_nodes")}},
			"site": schema.StringAttribute{Optional: true, MarkdownDescription: "The site of `pin_site`.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 64)}},
			"nodes": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "The nodes of `pin_nodes`.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 64)}},
			"strict": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "The members run only where the policy says (default: preferably there)."},
			"state": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("started"),
				MarkdownDescription: "The members' HA state: `started` (default), `stopped` or `ignored`.",
				Validators:          []validator.String{stringvalidator.OneOf("started", "stopped", "ignored")}},
			"description": schema.StringAttribute{Optional: true, MarkdownDescription: "A description, one line.", Validators: []validator.String{
				stringvalidator.LengthBetween(1, 200), stringvalidator.RegexMatches(oneLineRE, "must be one line")}},
		},
	}
}

func (r *availabilityGroupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var m agModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var mem agMembersModel
	if known(m.Members) && as(ctx, m.Members, &mem, &resp.Diagnostics) && mem.VMIDs.IsNull() && mem.Tags.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("members"), "No members", "members need vmids or tags")
	}
	if !known(m.Policy) {
		return
	}
	policy := m.Policy.ValueString()
	switch {
	case policy == "pin_site" && m.Site.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root("site"), "No site", `policy "pin_site" needs site`)
	case policy == "pin_nodes" && m.Nodes.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root("nodes"), "No nodes", `policy "pin_nodes" needs nodes`)
	}
	if policy != "pin_site" && !m.Site.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("site"), "A site the policy does not take",
			`site is the site of policy "pin_site"`)
	}
	if policy != "pin_nodes" && !m.Nodes.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("nodes"), "Nodes the policy does not take",
			`nodes are the nodes of policy "pin_nodes"`)
	}
}

func (r *availabilityGroupResource) agPath(m agModel) string {
	return "/availability-groups/" + url.PathEscape(m.Cluster.ValueString()) + "/" + url.PathEscape(m.Name.ValueString())
}

func (r *availabilityGroupResource) read(ctx context.Context, m *agModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.agPath(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the availability group", err)
		return true
	}
	var got struct {
		Members struct {
			Tags  []string `json:"tags"`
			VMIDs []int64  `json:"vmids"`
		} `json:"members"`
		Policy      string   `json:"policy"`
		Site        *string  `json:"site"`
		Nodes       []string `json:"nodes"`
		Strict      bool     `json:"strict"`
		State       string   `json:"state"`
		Description string   `json:"description"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the availability group", err.Error())
		return true
	}
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + m.Name.ValueString())
	vmids := types.SetNull(types.Int64Type)
	if len(got.Members.VMIDs) > 0 {
		var d diag.Diagnostics
		vmids, d = types.SetValueFrom(ctx, types.Int64Type, got.Members.VMIDs)
		diags.Append(d...)
	}
	m.Members = objectOf(ctx, agMembersTypes, agMembersModel{VMIDs: vmids, Tags: setOrNull(ctx, got.Members.Tags, diags)},
		diags)
	m.Policy, m.Strict, m.State = types.StringValue(got.Policy), types.BoolValue(got.Strict), types.StringValue(got.State)
	m.Site = types.StringNull()
	if got.Site != nil && *got.Site != "" {
		m.Site = types.StringValue(*got.Site)
	}
	m.Nodes = setOrNull(ctx, got.Nodes, diags)
	m.Description = strOrNull(got.Description)
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

// body is the whole group, as its PUT replaces it.
func (r *availabilityGroupResource) body(ctx context.Context, m agModel, diags *diag.Diagnostics) map[string]any {
	var mem agMembersModel
	as(ctx, m.Members, &mem, diags)
	var vmids []int64
	if !mem.VMIDs.IsNull() {
		diags.Append(mem.VMIDs.ElementsAs(ctx, &vmids, false)...)
	}
	slices.Sort(vmids)
	tags, nodes := stringsOf(ctx, mem.Tags, diags), stringsOf(ctx, m.Nodes, diags)
	slices.Sort(tags)
	slices.Sort(nodes)
	b := map[string]any{"members": map[string]any{"vmids": append([]int64{}, vmids...), "tags": append([]string{}, tags...)},
		"policy": m.Policy.ValueString(), "nodes": append([]string{}, nodes...), "strict": m.Strict.ValueBool(),
		"state": m.State.ValueString(), "description": m.Description.ValueString(), "site": nil}
	if known(m.Site) {
		b["site"] = m.Site.ValueString()
	}
	return b
}

func (r *availabilityGroupResource) put(ctx context.Context, m agModel, etag string, diags *diag.Diagnostics) {
	body := r.body(ctx, m, diags)
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.agPath(m), Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the availability group", err)
	}
}

func (r *availabilityGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m agModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The availability group exists",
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

func (r *availabilityGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m agModel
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

func (r *availabilityGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m agModel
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

func (r *availabilityGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m agModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.agPath(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the availability group", err)
	}
}

func (r *availabilityGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	cluster, name, err := split2(req.ID, "«cluster/name»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
