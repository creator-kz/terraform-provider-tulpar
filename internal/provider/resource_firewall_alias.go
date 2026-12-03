// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"strings"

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
	resources = append(resources, func() resource.Resource { return &aliasResource{base: needing("objects.etag")} })
}

// aliasResource is a name of an address or a network the cluster's firewall rules use.
type aliasResource struct{ base }

var _ resource.ResourceWithImportState = &aliasResource{}

type aliasModel struct {
	ID      types.String `tfsdk:"id"`
	Cluster types.String `tfsdk:"cluster"`
	Name    types.String `tfsdk:"name"`
	CIDR    types.String `tfsdk:"cidr"`
	Comment types.String `tfsdk:"comment"`
}

func (r *aliasResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_alias"
}

func (r *aliasResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A name of an address or a network that the cluster's firewall rules use in `source` " +
			"and `dest`.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/dns`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "A Latin letter, then letters, digits, `-` and `_` (up to 64).",
				Validators: []validator.String{stringvalidator.RegexMatches(setNameRE,
					"must be a Latin letter, then letters, digits, - and _ (up to 64)")}},
			"cidr": schema.StringAttribute{Required: true, MarkdownDescription: "`10.0.0.53` or `10.0.0.0/24`."},
			"comment": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "A comment, one line.",
				Validators: comment(false)},
		},
	}
}

func (r *aliasResource) path(m aliasModel) string {
	return "/firewall/" + url.PathEscape(m.Cluster.ValueString()) + "/aliases/" + url.PathEscape(m.Name.ValueString())
}

// read finds the alias in its cluster's firewall (an alias has no read of its own; each carries its ETag).
func (r *aliasResource) read(ctx context.Context, m *aliasModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: "/firewall/" + url.PathEscape(m.Cluster.ValueString())})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the aliases", err)
		return true
	}
	var got struct {
		Aliases []struct {
			Name    string `json:"name"`
			CIDR    string `json:"cidr"`
			Comment string `json:"comment"`
			ETag    string `json:"etag"`
		} `json:"aliases"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the aliases", err.Error())
		return true
	}
	for _, a := range got.Aliases {
		if strings.EqualFold(a.Name, m.Name.ValueString()) {
			// the name stays as written: EVI's names of aliases do not tell the case
			m.ID = types.StringValue(m.Cluster.ValueString() + "/" + m.Name.ValueString())
			m.CIDR, m.Comment = types.StringValue(a.CIDR), types.StringValue(a.Comment)
			keepETag(ctx, p, a.ETag, diags)
			return true
		}
	}
	return false
}

func (r *aliasResource) put(ctx context.Context, m aliasModel, etag string, diags *diag.Diagnostics) {
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: r.path(m),
		Body: map[string]any{"cidr": m.CIDR.ValueString(), "comment": m.Comment.ValueString()}, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the alias", err)
	}
}

func (r *aliasResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m aliasModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The alias exists",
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

func (r *aliasResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m aliasModel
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

func (r *aliasResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m aliasModel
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

func (r *aliasResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m aliasModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the alias", err)
	}
}

func (r *aliasResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, name, err := split2(req.ID, "«cluster/alias»")
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
