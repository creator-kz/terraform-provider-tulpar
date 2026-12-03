// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The own backup's objects (Tulpar 1.32, the capability «backup»): repositories, targets, media pools, copy policies
// and restore tests are entries of the site's seed, each read with the ETag of its settings and written whole
// (`PUT /backup/{kind}/{name}`, `existing`, `If-Match`). One resource type serves them all, told what its fields
// are; a secret (an S3 target's key, an SMB repository's password) is a write-only attribute: never in the plan or
// the state, written by `PUT …/secret` when the resource is made or its version changes.

var backupNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// bkField is an attribute of a backup object, named as the seed names its field.
type bkField struct {
	name     string
	kind     string // "string", "int", "bool", "list", "object"
	desc     string
	re       *regexp.Regexp // a string's (and a list's items') pattern
	reSays   string
	min, max int64 // an int's bounds; both 0 — none
	enum     []string
	required bool
	replace  bool
	sub      []bkField // an object's fields (int, bool, list)
}

// bkSecret is a write-only secret of the objects of one type, written by `PUT /backup/{kind}/{name}/secret`.
type bkSecret struct {
	attr, version, onlyType, desc string
}

type backupResource struct {
	base
	typeName, kind, title, desc string
	fields                      []bkField
	secret                      *bkSecret
}

var (
	_ resource.ResourceWithImportState    = &backupResource{}
	_ resource.ResourceWithValidateConfig = &backupResource{}
)

func (r *backupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeName
}

func (f bkField) attribute() schema.Attribute {
	var pm []planmodifier.String
	if f.replace {
		pm = []planmodifier.String{stringplanmodifier.RequiresReplace()}
	}
	switch f.kind {
	case "int":
		var v []validator.Int64
		if f.min != 0 || f.max != 0 {
			v = append(v, int64validator.Between(f.min, f.max))
		}
		return schema.Int64Attribute{Optional: !f.required, Required: f.required, MarkdownDescription: f.desc,
			Validators: v}
	case "bool":
		return schema.BoolAttribute{Optional: !f.required, Required: f.required, MarkdownDescription: f.desc}
	case "list":
		var v []validator.List
		if f.re != nil {
			v = append(v, listItems(f.re, f.reSays))
		}
		return schema.ListAttribute{ElementType: types.StringType, Optional: !f.required, Required: f.required,
			MarkdownDescription: f.desc, Validators: v}
	case "object":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		return schema.SingleNestedAttribute{Optional: !f.required, Required: f.required, MarkdownDescription: f.desc,
			Attributes: sub}
	}
	var v []validator.String
	if f.re != nil {
		v = append(v, stringvalidator.RegexMatches(f.re, f.reSays))
	}
	if len(f.enum) > 0 {
		v = append(v, stringvalidator.OneOf(f.enum...))
	}
	return schema.StringAttribute{Optional: !f.required, Required: f.required, MarkdownDescription: f.desc,
		Validators: v, PlanModifiers: pm}
}

func (f bkField) attrType() attr.Type {
	switch f.kind {
	case "int":
		return types.Int64Type
	case "bool":
		return types.BoolType
	case "list":
		return types.ListType{ElemType: types.StringType}
	case "object":
		at := map[string]attr.Type{}
		for _, s := range f.sub {
			at[s.name] = s.attrType()
		}
		return types.ObjectType{AttrTypes: at}
	}
	return types.StringType
}

func (r *backupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its name."},
		"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
			MarkdownDescription: "Up to 32 lower-case Latin letters, digits and `-`, a letter first; one name across " +
				"the repositories, targets, media pools, copy policies and restore tests of the site.",
			Validators: []validator.String{stringvalidator.RegexMatches(backupNameRE,
				"must be up to 32 lower-case Latin letters, digits and -, a letter first")}},
	}
	for _, f := range r.fields {
		attrs[f.name] = f.attribute()
	}
	if s := r.secret; s != nil {
		attrs[s.attr] = schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true,
			MarkdownDescription: s.desc + " Write-only (Terraform 1.11+ or OpenTofu 1.11+): never in the plan or the " +
				"state; written when the resource is made and when `" + s.version + "` changes.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 512)}}
		attrs[s.version] = schema.Int64Attribute{Optional: true,
			MarkdownDescription: "Change it (1, 2, …) to write `" + s.attr + "` again."}
		attrs["secret_set"] = schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Whether the site keeps a secret for it (it is never read back)."}
	}
	resp.Schema = schema.Schema{MarkdownDescription: r.desc, Attributes: attrs}
}

func (r *backupResource) path(name string) string {
	return "/backup/" + r.kind + "/" + url.PathEscape(name)
}

// ValidateConfig: a secret only where the type has one.
func (r *backupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	s := r.secret
	if s == nil {
		return
	}
	var typ, secret types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(s.attr), &secret)...)
	if typ.IsUnknown() || typ.IsNull() || secret.IsNull() || typ.ValueString() == s.onlyType {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root(s.attr), "No secret for this type",
		fmt.Sprintf("Only %s of the type «%s» has %s: remove it.", r.title, s.onlyType, s.attr))
}

// getter is a plan, a state or a configuration.
type getter interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

type setter interface {
	SetAttribute(ctx context.Context, p path.Path, val any) diag.Diagnostics
}

// body: the object's fields from the plan as the API takes them (a field left out — not sent).
func (r *backupResource) body(ctx context.Context, g getter, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for _, f := range r.fields {
		if v := fieldValue(ctx, g, path.Root(f.name), f, diags); v != nil {
			out[f.name] = v
		}
	}
	return out
}

func fieldValue(ctx context.Context, g getter, p path.Path, f bkField, diags *diag.Diagnostics) any {
	switch f.kind {
	case "int":
		var v types.Int64
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		return v.ValueInt64()
	case "bool":
		var v types.Bool
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		return v.ValueBool()
	case "list":
		var v types.List
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := []string{}
		diags.Append(v.ElementsAs(ctx, &out, false)...)
		return out
	case "object":
		var v types.Object
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := map[string]any{}
		for _, s := range f.sub {
			if x := fieldValue(ctx, g, p.AtName(s.name), s, diags); x != nil {
				out[s.name] = x
			}
		}
		return out
	}
	var v types.String
	diags.Append(g.GetAttribute(ctx, p, &v)...)
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueString()
}

// attrValue is the API's value of a field as its attribute (absent — null).
func attrValue(ctx context.Context, f bkField, v any, diags *diag.Diagnostics) attr.Value {
	switch f.kind {
	case "int":
		if v == nil {
			return types.Int64Null()
		}
		return asInt64(v)
	case "bool":
		if v == nil {
			return types.BoolNull()
		}
		return types.BoolValue(truthy(v))
	case "list":
		items, ok := v.([]any)
		if v == nil || !ok {
			return types.ListNull(types.StringType)
		}
		out := make([]string, 0, len(items))
		for _, x := range items {
			out = append(out, asString(x))
		}
		l, d := types.ListValueFrom(ctx, types.StringType, out)
		diags.Append(d...)
		return l
	case "object":
		at := f.attrType().(types.ObjectType).AttrTypes
		m, ok := v.(map[string]any)
		if v == nil || !ok {
			return types.ObjectNull(at)
		}
		vals := map[string]attr.Value{}
		for _, s := range f.sub {
			vals[s.name] = attrValue(ctx, s, m[s.name], diags)
		}
		o, d := types.ObjectValue(at, vals)
		diags.Append(d...)
		return o
	}
	if v == nil {
		return types.StringNull()
	}
	return types.StringValue(asString(v))
}

// read fills the state from the API (the ETag into private); false — the object is gone.
func (r *backupResource) read(ctx context.Context, name string, st setter, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(name)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read "+r.title, err)
		return true
	}
	got := map[string]any{}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read "+r.title, err.Error())
		return true
	}
	diags.Append(st.SetAttribute(ctx, path.Root("id"), asString(got["name"]))...)
	diags.Append(st.SetAttribute(ctx, path.Root("name"), asString(got["name"]))...)
	for _, f := range r.fields {
		diags.Append(st.SetAttribute(ctx, path.Root(f.name), attrValue(ctx, f, got[f.name], diags))...)
	}
	if r.secret != nil {
		diags.Append(st.SetAttribute(ctx, path.Root("secret_set"), truthy(got["secret_set"]))...)
	}
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *backupResource) name(ctx context.Context, g getter, diags *diag.Diagnostics) string {
	var n types.String
	diags.Append(g.GetAttribute(ctx, path.Root("name"), &n)...)
	return n.ValueString()
}

// writeSecret: the write-only secret of the configuration, when it has one.
func (r *backupResource) writeSecret(ctx context.Context, cfg getter, name string, diags *diag.Diagnostics) {
	var s types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root(r.secret.attr), &s)...)
	if s.IsNull() || s.IsUnknown() || diags.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(name) + "/secret",
		Body: map[string]any{"value": s.ValueString()}})
	if err != nil {
		fail(diags, "Cannot write the secret of "+r.title, err)
	}
}

func (r *backupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	name := r.name(ctx, req.Plan, &resp.Diagnostics)
	body := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body["existing"] = false
	// the state stays null until the object is made: a refused create records nothing — a recorded one would be
	// tainted, and the next apply would delete the site's object of that name (made outside this configuration)
	if _, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(name), Body: body}); err != nil {
		if client.CodeOf(err) == "exists" {
			if _, got := r.c.Do(ctx, client.Request{Path: r.path(name)}); client.IsNotFound(got) {
				resp.Diagnostics.AddError("The name is taken", fmt.Sprintf("%s\n\nAnother backup object of the "+
					"site has the name %q: the repositories, targets, media pools, copy policies and restore tests "+
					"share one set of names.", err, name))
				return
			}
			resp.Diagnostics.AddError(strings.ToUpper(r.title[:1])+r.title[1:]+" exists",
				fmt.Sprintf("%s\n\nImport it: terraform import <address of this resource> %s", err, name))
			return
		}
		fail(&resp.Diagnostics, "Cannot make "+r.title, err)
		return
	}
	resp.State.Raw = req.Plan.Raw.Copy() // made: the plan, its computed values filled by the read below
	if r.secret != nil {
		r.writeSecret(ctx, req.Config, name, &resp.Diagnostics)
		var ver types.Int64
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(r.secret.version), &ver)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.secret.version), ver)...)
	}
	r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics)
}

func (r *backupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	name := r.name(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
	}
}

func (r *backupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	name := r.name(ctx, req.Plan, &resp.Diagnostics)
	body := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if r.changed(ctx, req, &resp.Diagnostics) {
		body["existing"] = true
		_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(name), Body: body,
			IfMatch: etagOf(ctx, req.Private)})
		if err != nil {
			// the state stays the prior one (the framework's): nothing of this change — a new secret's version
			// neither — is recorded, so the next apply makes it again
			fail(&resp.Diagnostics, "Cannot change "+r.title, err)
			return
		}
	}
	resp.State.Raw = req.Plan.Raw.Copy() // the plan, its computed values filled by the read below
	if r.secret != nil {
		var was, now types.Int64
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(r.secret.version), &was)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(r.secret.version), &now)...)
		if !was.Equal(now) {
			var wrote diag.Diagnostics
			r.writeSecret(ctx, req.Config, name, &wrote)
			if wrote.HasError() {
				now = was // not written: the version the state keeps is the one written, the next apply tries again
			}
			resp.Diagnostics.Append(wrote...)
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.secret.version), now)...)
	}
	r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics) // the object's fields as the API has them now
}

// changed: the object's own fields differ between the state and the plan (a new secret's version alone writes only
// the secret).
func (r *backupResource) changed(ctx context.Context, req resource.UpdateRequest, diags *diag.Diagnostics) bool {
	was, now := r.body(ctx, req.State, diags), r.body(ctx, req.Plan, diags)
	return fmt.Sprint(sorted(was)) != fmt.Sprint(sorted(now))
}

func sorted(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(out)
	return out
}

func (r *backupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	name := r.name(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: r.path(name), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete "+r.title, err)
	}
}

func (r *backupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// listItems validates each string of a list.
func listItems(re *regexp.Regexp, says string) validator.List {
	return listItemsValidator{re: re, says: says}
}

type listItemsValidator struct {
	re   *regexp.Regexp
	says string
}

func (v listItemsValidator) Description(context.Context) string         { return "each item " + v.says }
func (v listItemsValidator) MarkdownDescription(context.Context) string { return "each item " + v.says }
func (v listItemsValidator) ValidateList(ctx context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for i, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() || s.IsNull() {
			continue
		}
		if !v.re.MatchString(s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Bad value", fmt.Sprintf("%q %s", s.ValueString(),
				v.says))
		}
	}
}
