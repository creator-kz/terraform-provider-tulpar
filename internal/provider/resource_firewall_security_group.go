// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &secGroupResource{base: needing("objects.etag")} })
}

// secGroupResource is a security group of a cluster's firewall; its rules are a tulpar_firewall_rules of scope group.
type secGroupResource struct{ base }

var _ resource.ResourceWithImportState = &secGroupResource{}

type secGroupModel struct {
	ID      types.String `tfsdk:"id"`
	Cluster types.String `tfsdk:"cluster"`
	Name    types.String `tfsdk:"name"`
	Comment types.String `tfsdk:"comment"`
}

func (r *secGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_security_group"
}

func (r *secGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A security group of a cluster's firewall: a named list of rules that a rule of type " +
			"`group` applies. Its rules are a `tulpar_firewall_rules` with scope `group`; a group is deleted empty.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/web`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "2–18 characters: a Latin letter, then letters, digits, `-` and `_`.",
				Validators: []validator.String{stringvalidator.RegexMatches(groupNameRE,
					"must be 2–18 characters: a Latin letter, then letters, digits, - and _")}},
			"comment": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "A comment, one line.",
				Validators: comment(false)},
		},
	}
}

func (r *secGroupResource) path(m secGroupModel) string {
	return "/firewall/" + url.PathEscape(m.Cluster.ValueString()) + "/groups/" + url.PathEscape(m.Name.ValueString())
}

func (r *secGroupResource) read(ctx context.Context, m *secGroupModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the security group", err)
		return true
	}
	var got struct {
		Comment string `json:"comment"`
		ETag    string `json:"etag"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the security group", err.Error())
		return true
	}
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + m.Name.ValueString())
	m.Comment = types.StringValue(got.Comment)
	keepETag(ctx, p, got.ETag, diags) // the group's own; the header is its rules' list's
	return true
}

func (r *secGroupResource) put(ctx context.Context, m secGroupModel, etag string, diags *diag.Diagnostics) {
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.path(m),
		Body: map[string]any{"comment": m.Comment.ValueString()}, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the security group", err)
	}
}

func (r *secGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m secGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The security group exists",
				"Import it: terraform import <address> "+m.Cluster.ValueString()+"/"+m.Name.ValueString())
		}
		return
	}
	r.put(ctx, m, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *secGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m secGroupModel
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

func (r *secGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m secGroupModel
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

func (r *secGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m secGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the security group", err)
	}
}

func (r *secGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, name, err := split2(req.ID, "«cluster/group»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
