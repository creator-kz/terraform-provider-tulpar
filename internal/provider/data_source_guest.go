// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources, func() datasource.DataSource { return &guestDataSource{} })
}

// --- tulpar_guest ---------------------------------------------------------------------------------------------------

// guestDataSource is one guest — a VM or a container — by its number, whatever its kind (1.38.0: GET /guests).
type guestDataSource struct{ c *client.Client }

type guestModel struct {
	ID       types.String `tfsdk:"id"`
	Cluster  types.String `tfsdk:"cluster"`
	VMID     types.Int64  `tfsdk:"vmid"`
	Kind     types.String `tfsdk:"kind"`
	Name     types.String `tfsdk:"name"`
	Node     types.String `tfsdk:"node"`
	Status   types.String `tfsdk:"status"`
	Template types.Bool   `tfsdk:"template"`
	Pool     types.String `tfsdk:"pool"`
	Tags     types.List   `tfsdk:"tags"`
}

func (d *guestDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_guest"
}

func (d *guestDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One guest of a cluster — a VM or a container — by its number, when its kind is not " +
			"known beforehand: its kind, name, node, state, template mark, pool and tags.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, MarkdownDescription: "«cluster/vmid»."},
			"cluster": schema.StringAttribute{Required: true, MarkdownDescription: "Its cluster: `c1`."},
			"vmid": schema.Int64Attribute{Required: true, MarkdownDescription: "Its number.",
				Validators: []validator.Int64{int64validator.Between(100, 999999999)}},
			"kind":     schema.StringAttribute{Computed: true, MarkdownDescription: "`vm` or `container`."},
			"name":     schema.StringAttribute{Computed: true, MarkdownDescription: "Its name."},
			"node":     schema.StringAttribute{Computed: true, MarkdownDescription: "The node it is on now."},
			"status":   schema.StringAttribute{Computed: true, MarkdownDescription: "`running`, `stopped`, `paused`."},
			"template": schema.BoolAttribute{Computed: true, MarkdownDescription: "A template."},
			"pool":     schema.StringAttribute{Computed: true, MarkdownDescription: "Its resource pool (empty — none)."},
			"tags": schema.ListAttribute{Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Its tags."},
		},
	}
}

func (d *guestDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *guestDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	var m guestModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := d.c.Need(ctx, "guests.reads"); err != nil {
		resp.Diagnostics.AddError("Cannot read the guest", err.Error())
		return
	}
	r, err := d.c.Do(ctx, client.Request{Path: fmt.Sprintf("/guests/%s/%d", url.PathEscape(m.Cluster.ValueString()),
		m.VMID.ValueInt64())})
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the guest", err.Error())
		return
	}
	var got struct {
		ID       string   `json:"id"`
		Kind     string   `json:"kind"`
		Name     string   `json:"name"`
		Node     string   `json:"node"`
		Status   string   `json:"status"`
		Template bool     `json:"template"`
		Pool     *string  `json:"pool"`
		Tags     []string `json:"tags"`
	}
	if err := r.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the guest", err.Error())
		return
	}
	tags, diags := types.ListValueFrom(ctx, types.StringType, append([]string{}, got.Tags...))
	resp.Diagnostics.Append(diags...)
	pool := ""
	if got.Pool != nil {
		pool = *got.Pool
	}
	m.ID, m.Kind, m.Name = types.StringValue(got.ID), types.StringValue(got.Kind), types.StringValue(got.Name)
	m.Node, m.Status, m.Template = types.StringValue(got.Node), types.StringValue(got.Status), types.BoolValue(got.Template)
	m.Pool, m.Tags = types.StringValue(pool), tags
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
