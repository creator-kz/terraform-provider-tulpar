// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "services", desc: "The data services' instances of the site: what each was " +
			"asked for as it acts and what its plan gave it. Needs Tulpar 1.34.0+ and the licence's function " +
			"«services».", path: "/services", need: "services", items: "instances",
			args: []arg{{name: "kind", desc: "Only of this kind (`postgresql`, `redis`, …)."}},
			fields: []field{
				{name: "name", typ: str, desc: "The instance."}, {name: "kind", typ: str, desc: "Its service."},
				{name: "mode", typ: str, desc: "`single` or `ha`."}, {name: "scheme", typ: str, desc: "Its scheme."},
				{name: "members", typ: i64, desc: "Its VMs."},
				{name: "ips", typ: slist, desc: "Its members' addresses."},
				{name: "nodes", typ: slist, desc: "Its members' hypervisors."},
				{name: "vip", typ: str, desc: "Its VIP (`ha`)."},
				{name: "ro_vip", typ: str, desc: "PostgreSQL: the replicas' VIP."},
				{name: "endpoint", typ: str, desc: "The address clients use."},
				{name: "version", typ: str, desc: "The service's version."},
				{name: "used_by", typ: slist, desc: "The Keycloak instances that use it."}}}),
		newList(listSpec{typeName: "tuning_rules", desc: "The rules of the node tuning — Tulpar's catalog and those " +
			"the nodes report — with what the site's profile and explicit lists make of each. Needs Tulpar 1.34.0+ " +
			"and the licence's function «tuning».", path: "/tuning", need: "tuning", items: "rules", from: "rules",
			args: []arg{{name: "choice", desc: "Only `enable`d, `disable`d or by the profile (`default`)."}},
			fields: []field{
				{name: "id", typ: str, desc: "The rule (`TUN-NIC-RING`)."}, {name: "title", typ: str, desc: "What it is."},
				{name: "description", typ: str, desc: "What it does."},
				{name: "reboot", typ: boo, desc: "It acts from the next boot (applied only when enabled explicitly)."},
				{name: "profiles", typ: slist, desc: "The profiles that apply it (none — a rule the nodes alone know)."},
				{name: "choice", typ: str, desc: "`enable`, `disable` or `default` (the profile's)."},
				{name: "effective", typ: boo, desc: "Whether it applies (none — unknown)."},
				{name: "pending", typ: i64, desc: "Nodes that have not applied it yet."}}}),
		func() datasource.DataSource { return &sanLunsDataSource{} },
	)
}

// sanLunsDataSource is the LUNs the nodes of the site's clusters report (with the seed's): the inventory a
// `tulpar_san_lun` is chosen from.
type sanLunsDataSource struct{ c *client.Client }

var sanLunTypes = map[string]attr.Type{"cluster": types.StringType, "wwid": types.StringType,
	"alias": types.StringType, "vendor": types.StringType, "product": types.StringType, "size_bytes": types.Int64Type,
	"transport": types.StringType, "boot": types.BoolType, "in_seed": types.BoolType, "in_use": slist,
	"vg": types.StringType, "storage": types.StringType, "seen_by": slist, "paths_ok": types.Int64Type,
	"paths_total": types.Int64Type, "problem": types.BoolType}

func (d *sanLunsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_san_luns"
}

func (d *sanLunsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	c := func(t attr.Type, desc string) schema.Attribute { return computedOf(t, desc) }
	resp.Schema = schema.Schema{
		MarkdownDescription: "The LUNs the nodes of the site's clusters report (the reports come every 2 minutes) " +
			"with the seed's: the inventory a `tulpar_san_lun` is chosen from. Needs Tulpar 1.34.0+ and the " +
			"licence's function «san».",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, MarkdownDescription: "The read's identifier."},
			"cluster": schema.StringAttribute{Optional: true, MarkdownDescription: "Only this cluster's."},
			"free": schema.BoolAttribute{Optional: true, MarkdownDescription: "`true` — only those not in the seed, " +
				"not a boot LUN and with nothing on them, or with a volume group only (those a `tulpar_san_lun` takes)."},
			"luns": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The LUNs, problems first.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"cluster": c(types.StringType, "Its cluster."), "wwid": c(types.StringType, "Its WWID."),
					"alias": c(types.StringType, "Its alias."), "vendor": c(types.StringType, "Its array's vendor."),
					"product":     c(types.StringType, "Its array's product."),
					"size_bytes":  c(types.Int64Type, "Its size, bytes."),
					"transport":   c(types.StringType, "`fc`, `iscsi`, …"),
					"boot":        c(types.BoolType, "A node boots from it."),
					"in_seed":     c(types.BoolType, "The seed has it (attached)."),
					"in_use":      c(slist, "What the nodes see on it: `empty`, `lvm:<vg>`, `fs:<type>`, …"),
					"vg":          c(types.StringType, "Its volume group."),
					"storage":     c(types.StringType, "Its storage (attached)."),
					"seen_by":     c(slist, "The nodes that see it."),
					"paths_ok":    c(types.Int64Type, "Its usable paths over the nodes."),
					"paths_total": c(types.Int64Type, "Its paths over the nodes."),
					"problem":     c(types.BoolType, "A path is down, a node misses it, or it is gone."),
				}}},
		},
	}
}

func (d *sanLunsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

// sanFree: a LUN a `tulpar_san_lun` takes — not in the seed, not a boot one, nothing on it but a volume group.
func sanFree(r map[string]any) bool {
	if truthy(r["boot"]) || r["seed"] != nil {
		return false
	}
	uses, _ := r["in_use"].([]any)
	for _, u := range uses {
		s := asString(u)
		if s != "empty" && !(len(s) > 4 && s[:4] == "lvm:" && s != "lvm:-") {
			return false
		}
	}
	return len(uses) > 0
}

func (d *sanLunsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if err := d.c.Need(ctx, "san"); err != nil {
		resp.Diagnostics.AddError("The site cannot do this", err.Error())
		return
	}
	var cluster types.String
	var free types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("cluster"), &cluster)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("free"), &free)...)
	var query url.Values
	if known(cluster) && cluster.ValueString() != "" {
		query = url.Values{"cluster": {cluster.ValueString()}}
	}
	r, err := d.c.Do(ctx, client.Request{Path: "/san", Query: query})
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the SAN", err.Error())
		return
	}
	var got struct {
		Clusters []struct {
			Name string           `json:"name"`
			LUNs []map[string]any `json:"luns"`
		} `json:"clusters"`
	}
	if err := r.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the SAN", err.Error())
		return
	}
	var out []attr.Value
	for _, cl := range got.Clusters {
		for _, l := range cl.LUNs {
			if known(free) && free.ValueBool() && !sanFree(l) {
				continue
			}
			var seen []string
			nodes, _ := l["nodes"].([]any)
			for _, n := range nodes {
				if m, ok := n.(map[string]any); ok {
					seen = append(seen, asString(m["node"]))
				}
			}
			uses, _ := l["in_use"].([]any)
			var inUse []string
			for _, u := range uses {
				inUse = append(inUse, asString(u))
			}
			v := map[string]attr.Value{"cluster": types.StringValue(cl.Name),
				"wwid": types.StringValue(asString(l["wwid"])), "alias": strOrNull(asString(l["alias"])),
				"vendor": strOrNull(asString(l["vendor"])), "product": strOrNull(asString(l["product"])),
				"size_bytes": asInt64(l["size_bytes"]), "transport": strOrNull(asString(l["transport"])),
				"boot": types.BoolValue(truthy(l["boot"])), "in_seed": types.BoolValue(l["seed"] != nil),
				"in_use": listOfStrings(ctx, inUse, &resp.Diagnostics), "vg": strOrNull(asString(l["vg"])),
				"storage": strOrNull(asString(l["storage"])), "seen_by": listOfStrings(ctx, seen, &resp.Diagnostics),
				"paths_ok": asInt64(l["paths_ok"]), "paths_total": asInt64(l["paths_total"]),
				"problem": types.BoolValue(truthy(l["problem"]))}
			obj, diags := types.ObjectValue(sanLunTypes, v)
			resp.Diagnostics.Append(diags...)
			out = append(out, obj)
		}
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: sanLunTypes}, out)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("luns"), list)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), types.StringValue("/san"))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("free"), free)...)
}
