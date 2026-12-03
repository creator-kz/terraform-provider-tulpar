// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources,
		func() datasource.DataSource { return &licenceDataSource{} },
		func() datasource.DataSource { return &vmDataSource{} },
	)
}

// --- tulpar_licence -------------------------------------------------------------------------------------------------

type licenceDataSource struct{ c *client.Client }

type licenceModel struct {
	ID              types.String `tfsdk:"id"`
	Mode            types.String `tfsdk:"mode"`
	DaysLeft        types.Int64  `tfsdk:"days_left"`
	Ends            types.String `tfsdk:"ends"`
	SocketsUsed     types.Int64  `tfsdk:"sockets_used"`
	SocketsLicensed types.Int64  `tfsdk:"sockets_licensed"`
}

func (d *licenceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_licence"
}

func (d *licenceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The site's licence: its mode (trial, licensed, grace, free, read-only), its term and sockets.",
		Attributes: map[string]schema.Attribute{
			"id":               schema.StringAttribute{Computed: true, MarkdownDescription: "`licence`."},
			"mode":             schema.StringAttribute{Computed: true, MarkdownDescription: "`trial`, `licensed`, `grace`, `free` or `read-only`."},
			"days_left":        schema.Int64Attribute{Computed: true, MarkdownDescription: "Days until the licence ends."},
			"ends":             schema.StringAttribute{Computed: true, MarkdownDescription: "The day it ends, YYYY-MM-DD."},
			"sockets_used":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Processor sockets of the nodes."},
			"sockets_licensed": schema.Int64Attribute{Computed: true, MarkdownDescription: "Processor sockets the licence covers."},
		},
	}
}

func (d *licenceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *licenceDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	r, err := d.c.Do(ctx, client.Request{Path: "/licence"})
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the licence", err.Error())
		return
	}
	var got struct {
		Mode            string  `json:"mode"`
		DaysLeft        *int64  `json:"days_left"`
		Ends            *string `json:"ends"`
		SocketsUsed     int64   `json:"sockets_used"`
		SocketsLicensed int64   `json:"sockets_licensed"`
	}
	if err := r.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the licence", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, licenceModel{ID: types.StringValue("licence"),
		Mode: types.StringValue(got.Mode), DaysLeft: types.Int64PointerValue(got.DaysLeft),
		Ends: types.StringPointerValue(got.Ends), SocketsUsed: types.Int64Value(got.SocketsUsed),
		SocketsLicensed: types.Int64Value(got.SocketsLicensed)})...)
}

// --- tulpar_vm ------------------------------------------------------------------------------------------------------

type vmDataSource struct{ c *client.Client }

type vmReadModel struct {
	ID       types.String `tfsdk:"id"`
	Cluster  types.String `tfsdk:"cluster"`
	VMID     types.Int64  `tfsdk:"vmid"`
	Name     types.String `tfsdk:"name"`
	Node     types.String `tfsdk:"node"`
	Pool     types.String `tfsdk:"pool"`
	Folder   types.Int64  `tfsdk:"folder_id"`
	Tags     types.List   `tfsdk:"tags"`
	Status   types.String `tfsdk:"status"`
	Template types.Bool   `tfsdk:"template"`
	CPUs     types.Int64  `tfsdk:"cpus"`
	MemMax   types.Int64  `tfsdk:"mem_max"`
	DiskMax  types.Int64  `tfsdk:"disk_max"`
}

func (d *vmDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vm"
}

func (d *vmDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One VM or template, by its number or its name in a cluster — for example the template " +
			"a `tulpar_vm` is cloned from.",
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "«cluster/vmid»."},
			"cluster":   schema.StringAttribute{Required: true, MarkdownDescription: "Its cluster."},
			"vmid":      schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Its number; or give `name`."},
			"name":      schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Its name (unique in the cluster)."},
			"node":      schema.StringAttribute{Computed: true, MarkdownDescription: "The node it is on now."},
			"pool":      schema.StringAttribute{Computed: true, MarkdownDescription: "Its resource pool."},
			"folder_id": schema.Int64Attribute{Computed: true, MarkdownDescription: "Its folder's id."},
			"tags":      schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Its tags."},
			"status":    schema.StringAttribute{Computed: true, MarkdownDescription: "`running`, `stopped`, `paused`."},
			"template":  schema.BoolAttribute{Computed: true, MarkdownDescription: "A template."},
			"cpus":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Its processors."},
			"mem_max":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Bytes."},
			"disk_max":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Bytes."},
		},
	}
}

func (d *vmDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

type guestRow struct {
	ID       string   `json:"id"`
	Cluster  string   `json:"cluster"`
	VMID     int64    `json:"vmid"`
	Name     string   `json:"name"`
	Node     string   `json:"node"`
	Pool     *string  `json:"pool"`
	Folder   *int64   `json:"folder"`
	Tags     []string `json:"tags"`
	Status   string   `json:"status"`
	Template bool     `json:"template"`
	CPUs     *int64   `json:"cpus"`
	MemMax   *int64   `json:"mem_max"`
	DiskMax  *int64   `json:"disk_max"`
}

func (d *vmDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	var m vmReadModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var row *guestRow
	switch {
	case !m.VMID.IsNull():
		r, err := d.c.Do(ctx, client.Request{Path: fmt.Sprintf("/vms/%s/%d", url.PathEscape(m.Cluster.ValueString()),
			m.VMID.ValueInt64())})
		if err != nil {
			resp.Diagnostics.AddError("Cannot read the VM", err.Error())
			return
		}
		row = &guestRow{}
		if err := r.JSON(row); err != nil {
			resp.Diagnostics.AddError("Cannot read the VM", err.Error())
			return
		}
	case !m.Name.IsNull():
		items, _, err := d.c.List(ctx, "/vms", nil)
		if err != nil {
			resp.Diagnostics.AddError("Cannot read the VMs", err.Error())
			return
		}
		for _, raw := range items {
			var g guestRow
			if json.Unmarshal(raw, &g) == nil && g.Cluster == m.Cluster.ValueString() && g.Name == m.Name.ValueString() {
				if row != nil {
					resp.Diagnostics.AddError("More than one VM of that name",
						fmt.Sprintf("%s has VMs %d and %d named %q: give vmid.", g.Cluster, row.VMID, g.VMID, g.Name))
					return
				}
				gg := g
				row = &gg
			}
		}
		if row == nil {
			resp.Diagnostics.AddError("No such VM", fmt.Sprintf("No VM named %q in the cluster %s (or out of reach of "+
				"the application).", m.Name.ValueString(), m.Cluster.ValueString()))
			return
		}
	default:
		resp.Diagnostics.AddError("vmid or name", "Give the VM's number (vmid) or its name.")
		return
	}
	tags, diags := types.ListValueFrom(ctx, types.StringType, nonNil(row.Tags))
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, vmReadModel{
		ID: types.StringValue(fmt.Sprintf("%s/%d", row.Cluster, row.VMID)), Cluster: types.StringValue(row.Cluster),
		VMID: types.Int64Value(row.VMID), Name: types.StringValue(row.Name), Node: types.StringValue(row.Node),
		Pool: types.StringPointerValue(row.Pool), Folder: types.Int64PointerValue(row.Folder), Tags: tags,
		Status: types.StringValue(row.Status), Template: types.BoolValue(row.Template),
		CPUs: types.Int64PointerValue(row.CPUs), MemMax: types.Int64PointerValue(row.MemMax),
		DiskMax: types.Int64PointerValue(row.DiskMax)})...)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
