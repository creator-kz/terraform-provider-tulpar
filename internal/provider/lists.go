// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// field is one attribute of a listed item: its name, its key in the API's JSON ("" — the same) and its type
// (string, int64, bool, float64 or a list of strings).
type field struct {
	name string
	from string
	typ  attr.Type
	desc string
}

// arg is an argument of a list's data source: in the address (`{name}` in its path, required) or a filter of the
// items (optional; a string equals the item's field, a bool equals it).
type arg struct {
	name   string
	field  string // the item's field it filters ("" — the same name)
	inPath bool
	isBool bool
	desc   string
}

// listSpec describes a data source that reads a list of the API.
type listSpec struct {
	typeName string // after «tulpar_»
	desc     string
	path     string // "/nodes", "/storages/{cluster}/{node}/{storage}/content"
	args     []arg
	items    string // the attribute holding the items
	fields   []field
	need     string // a capability the list needs ("" — none)
	paged    bool   // a list of the API's paging («next»); false — read once
	from     string // the JSON key of the array when not paged ("" — "items")
}

type listDataSource struct {
	c    *client.Client
	spec listSpec
}

func newList(spec listSpec) func() datasource.DataSource {
	return func() datasource.DataSource { return &listDataSource{spec: spec} }
}

func (d *listDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.spec.typeName
}

func (d *listDataSource) itemTypes() map[string]attr.Type {
	out := map[string]attr.Type{}
	for _, f := range d.spec.fields {
		out[f.name] = f.typ
	}
	return out
}

func (d *listDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The read's identifier (its address)."},
	}
	for _, a := range d.spec.args {
		if a.isBool {
			attrs[a.name] = schema.BoolAttribute{Optional: true, MarkdownDescription: a.desc}
		} else {
			attrs[a.name] = schema.StringAttribute{Required: a.inPath, Optional: !a.inPath, MarkdownDescription: a.desc}
		}
	}
	item := map[string]schema.Attribute{}
	for _, f := range d.spec.fields {
		item[f.name] = computedOf(f.typ, f.desc)
	}
	attrs[d.spec.items] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "What the API lists.",
		NestedObject: schema.NestedAttributeObject{Attributes: item}}
	resp.Schema = schema.Schema{MarkdownDescription: d.spec.desc, Attributes: attrs}
}

func computedOf(t attr.Type, desc string) schema.Attribute {
	switch t {
	case types.Int64Type:
		return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
	case types.BoolType:
		return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
	case types.Float64Type:
		return schema.Float64Attribute{Computed: true, MarkdownDescription: desc}
	case types.StringType:
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
}

func (d *listDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

func (d *listDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if d.spec.need != "" {
		if err := d.c.Need(ctx, d.spec.need); err != nil {
			resp.Diagnostics.AddError("The site cannot do this", err.Error())
			return
		}
	}
	strArgs := map[string]types.String{}
	boolArgs := map[string]types.Bool{}
	p := d.spec.path
	for _, a := range d.spec.args {
		if a.isBool {
			var v types.Bool
			resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(a.name), &v)...)
			boolArgs[a.name] = v
			continue
		}
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(a.name), &v)...)
		strArgs[a.name] = v
		if a.inPath {
			p = strings.ReplaceAll(p, "{"+a.name+"}", client.PathEscape(v.ValueString()))
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var raws []json.RawMessage
	if d.spec.paged {
		items, warnings, err := d.c.List(ctx, p, nil)
		if err != nil {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
		for _, w := range warnings {
			resp.Diagnostics.AddWarning("The API's warning", w)
		}
		raws = items
	} else {
		r, err := d.c.Do(ctx, client.Request{Path: p})
		if err != nil {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
		var page map[string]json.RawMessage
		if err := r.JSON(&page); err != nil {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
		key := d.spec.from
		if key == "" {
			key = "items"
		}
		if err := json.Unmarshal(page[key], &raws); err != nil && len(page[key]) > 0 {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
	}
	var out []attr.Value
	for _, raw := range raws {
		var item map[string]any
		if err := json.Unmarshal(raw, &item); err != nil {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
		if !d.keep(item, strArgs, boolArgs) {
			continue
		}
		obj, diags := d.object(item)
		resp.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}
		out = append(out, obj)
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: d.itemTypes()}, out)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.spec.items), list)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), types.StringValue(p))...)
	for _, a := range d.spec.args {
		if a.isBool {
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(a.name), boolArgs[a.name])...)
		} else {
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(a.name), strArgs[a.name])...)
		}
	}
}

// keep: the item passes the filters given.
func (d *listDataSource) keep(item map[string]any, strArgs map[string]types.String, boolArgs map[string]types.Bool) bool {
	for _, a := range d.spec.args {
		if a.inPath {
			continue
		}
		name := a.field
		if name == "" {
			name = a.name
		}
		if a.isBool {
			if v := boolArgs[a.name]; !v.IsNull() && !v.IsUnknown() {
				b, _ := item[name].(bool)
				if b != v.ValueBool() {
					return false
				}
			}
			continue
		}
		if v := strArgs[a.name]; !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
			if fmt.Sprint(item[name]) != v.ValueString() {
				return false
			}
		}
	}
	return true
}

func (d *listDataSource) object(item map[string]any) (attr.Value, diag.Diagnostics) {
	values := map[string]attr.Value{}
	for _, f := range d.spec.fields {
		key := f.from
		if key == "" {
			key = f.name
		}
		values[f.name] = valueOf(f.typ, item[key])
	}
	return types.ObjectValue(d.itemTypes(), values)
}

// valueOf is a JSON value as an attribute value of type t (null when absent or of another kind).
func valueOf(t attr.Type, v any) attr.Value {
	switch t {
	case types.StringType:
		switch x := v.(type) {
		case string:
			return types.StringValue(x)
		case nil:
			return types.StringNull()
		default:
			return types.StringValue(strings.TrimSuffix(fmt.Sprint(x), ".0"))
		}
	case types.Int64Type:
		if x, ok := v.(float64); ok {
			return types.Int64Value(int64(x))
		}
		return types.Int64Null()
	case types.Float64Type:
		if x, ok := v.(float64); ok {
			return types.Float64Value(x)
		}
		return types.Float64Null()
	case types.BoolType:
		if x, ok := v.(bool); ok {
			return types.BoolValue(x)
		}
		return types.BoolNull()
	}
	var elems []attr.Value
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			elems = append(elems, types.StringValue(fmt.Sprint(e)))
		}
	case string:
		for _, e := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
			elems = append(elems, types.StringValue(e))
		}
	}
	return types.ListValueMust(types.StringType, elems)
}

// clientOf is the API client the provider configured (nil before that).
func clientOf(data any, diags *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("%T is not the Tulpar client", data))
		return nil
	}
	return c
}

var (
	str   = types.StringType
	i64   = types.Int64Type
	boo   = types.BoolType
	slist = types.ListType{ElemType: types.StringType}
)
