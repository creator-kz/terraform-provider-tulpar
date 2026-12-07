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
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// Objects of the site's seed one section of the API keeps (`PUT {prefix}{kind}/{name}`, `existing`, `If-Match`): the
// own backup's (Tulpar 1.32, the capability «backup»: repositories, targets, media pools, copy policies, restore
// tests) and VDI's (1.33, «vdi»: pools, farms, applications, station groups, client policies, entitlements). Each is
// read with the ETag of its settings and written whole. One resource type serves them all, told what its fields are;
// a field the site fills when it is not given (a default) is optional and computed, kept from the state when the
// configuration leaves it out. A secret (an S3 target's key, an SMB repository's password) is a write-only
// attribute: never in the plan or the state, written by `PUT …/secret` when the resource is made or its version
// changes.

var backupNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

const backupNames = "the repositories, targets, media pools, copy policies and restore tests of the site share one " +
	"set of names"

// bkField is an attribute of a seed object, named as the seed names its field.
type bkField struct {
	name     string
	kind     string // "string", "int", "bool", "list" (strings), "ints", "object", "objects" (a list of objects)
	desc     string
	re       *regexp.Regexp // a string's (and a list's items') pattern
	reSays   string
	min, max int64 // an int's (and an int list's items') bounds; both 0 — none
	enum     []string
	required bool
	replace  bool
	computed bool      // the site fills it when it is not given: optional and computed, kept from the state
	readOnly bool      // the site's alone (a pool's first VM number): computed, never sent
	sub      []bkField // an object's fields
	// keepUnless: a computed string's or number's state is kept unless one of these fields (strings) changes — the
	// site works it out from them
	keepUnless []string
	unique     bool  // a list's items differ (the site would drop a repeated one)
	minItems   int64 // a list's fewest items (the site drops an empty list)
	falseOnly  bool  // a flag the site keeps only when false
	trueOnly   bool  // a flag the site keeps only when true (1.34: a middleware's frame_deny)
	cidr       bool  // a list of networks, each as the site writes it (its address: 10.0.0.0/8)
	portal     bool  // a list of iSCSI portals, each as the site writes it (the port 3260 left out)
	// emptyMeansAll: a set the site keeps empty when it names everything (a LUN's nodes — all of its cluster): read
	// empty, the value planned is kept
	emptyMeansAll bool
	// dflt: the value an omitted attribute has (Tulpar 1.35: the definitions of configuration management, whose
	// answers carry every field) — "" for a string, false, a number, []string{} for an empty set or set of objects;
	// nil — none
	dflt any
	// createOnly: sent when the object is made only, kept from the plan (an Ansible credential's generate); it
	// replaces the object when it changes
	createOnly bool
	// nonEmpty: a string given is not empty (a field of a set's object: the site's "" reads as not given)
	nonEmpty bool
	// notRead: sent, never read back — kept as planned (a Jenkins credential's user: Jenkins does not tell it)
	notRead bool
	// local: the provider's own, neither sent nor read (a Puppet environment's deploy)
	local bool
}

// bkFiles is a map of the object's files (path → content) the resource writes through `PUT {path}/file` and
// removes through `DELETE {path}/file?path=` (1.35: an Ansible project's, a Puppet environment's code in the
// console); files it does not name are left. onlySource — the value of `source` that has them ("local").
type bkFiles struct {
	attr, onlySource, desc string
}

// bkSecret is a write-only secret of the objects of one type, written by `PUT /backup/{kind}/{name}/secret`.
type bkSecret struct {
	attr, version, onlyType, desc string
}

// bkInline is a write-only field sent in the object's own `PUT` (a basic-auth middleware's users, Tulpar 1.34): the
// attribute `attr` of the configuration as the field `field`, when the object is made and when `version` changes; a
// `PUT` without it keeps what the site has. The site answers only whether it is set (`set`). replaces: a new
// version makes the object anew (1.35: a Jenkins credential — Jenkins keeps no secret a `PUT` could leave out);
// required: the configuration always gives it.
type bkInline struct {
	attr, version, field, set, onlyType, desc string
	replaces, required                        bool
	setDesc                                   string // what `set` says ("" — of several secrets)
}

type seedResource struct {
	base
	typeName, kind, title, desc string
	prefix                      string // the section's path: "/backup/" (none given) or "/vdi/"
	key                         string // the attribute that names the object: "name" (none given) or "to"
	keyRE                       *regexp.Regexp
	keyDesc, keySays            string
	names                       string // which objects share one set of names (said when a name is taken)
	confirm                     bool   // a deletion confirms the name (`?confirm=<name>`: a VDI pool)
	noExisting                  bool   // a `PUT` takes no `existing` (an entitlement)
	fields                      []bkField
	secret                      *bkSecret
	inline                      *bkInline
	// waits: a change answers 202 with the platform job that applies it, which is waited for (1.34: the ingress)
	waits bool
	// flatten turns the API's answer into the fields (a target's nested `chap`); prepare completes a body before it
	// is sent (a LUN's confirmation); deleteSays — a removal's warning title, its text the API's message
	flatten    func(got map[string]any)
	prepare    func(name string, body map[string]any)
	deleteSays string
	check      func(ctx context.Context, cfg getter, diags *diag.Diagnostics) // more of ValidateConfig
	files      *bkFiles
	// scope: the attribute that names the object's owner in its path (1.35: `instance` — a Jenkins or Puppet
	// instance: `{prefix}{instance}/{kind}/{name}`, imported as `instance/name`); "" — none
	scope, scopeDesc string
	scopeRE          *regexp.Regexp
	// notes: the answer's notes are warnings (1.35: a Puppet classification the server did not take — kept in the
	// console, said)
	notes bool
	// afterWrite runs when the object was made or changed (its files written), before it is read: a Puppet
	// environment's deployment
	afterWrite func(ctx context.Context, r *seedResource, name string, plan getter, diags *diag.Diagnostics)
}

var (
	_ resource.ResourceWithImportState    = &seedResource{}
	_ resource.ResourceWithValidateConfig = &seedResource{}
)

func (r *seedResource) keyName() string {
	if r.key == "" {
		return "name"
	}
	return r.key
}

func (r *seedResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeName
}

func (f bkField) attribute() schema.Attribute {
	opt, req, comp := !f.required, f.required, f.computed && !f.required
	desc := f.desc
	if comp {
		desc += " Not given — the site's default (kept once read)."
	}
	if f.dflt != nil && !f.required {
		comp = true
		return f.withDefault(desc)
	}
	if f.readOnly {
		opt, req, comp = false, false, true
	}
	switch f.kind {
	case "int":
		var v []validator.Int64
		if f.min != 0 || f.max != 0 {
			v = append(v, int64validator.Between(f.min, f.max))
		}
		var pm []planmodifier.Int64
		if comp && len(f.keepUnless) > 0 {
			pm = append(pm, keepUnless{f.keepUnless})
		} else if comp {
			pm = append(pm, int64planmodifier.UseStateForUnknown())
		}
		if f.replace {
			pm = append(pm, int64planmodifier.RequiresReplace())
		}
		return schema.Int64Attribute{Optional: opt, Required: req, Computed: comp, MarkdownDescription: desc,
			Validators: v, PlanModifiers: pm}
	case "bool":
		var pm []planmodifier.Bool
		if comp {
			pm = append(pm, boolplanmodifier.UseStateForUnknown())
		}
		switch {
		case f.replace && f.createOnly: // imported, the state has none: taken as planned, the object kept
			pm = append(pm, boolplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.BoolRequest,
				resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
				resp.RequiresReplace = !req.StateValue.IsNull()
			}, "Changing it makes a new one.", "Changing it makes a new one."))
		case f.replace:
			pm = append(pm, boolplanmodifier.RequiresReplace())
		}
		var v []validator.Bool
		if f.falseOnly {
			v = append(v, falseOnly{})
		}
		if f.trueOnly {
			v = append(v, onlyTrue{})
		}
		return schema.BoolAttribute{Optional: opt, Required: req, Computed: comp, MarkdownDescription: desc,
			Validators: v, PlanModifiers: pm}
	case "list", "ints":
		var v []validator.List
		if f.re != nil {
			v = append(v, listItems(f.re, f.reSays))
		}
		if f.cidr {
			v = append(v, cidrList{})
		}
		if f.portal {
			v = append(v, portalList{})
		}
		if f.kind == "ints" && (f.min != 0 || f.max != 0) {
			v = append(v, listvalidator.ValueInt64sAre(int64validator.Between(f.min, f.max)))
		}
		if f.unique {
			v = append(v, listvalidator.UniqueValues())
		}
		if f.minItems > 0 {
			v = append(v, listvalidator.SizeAtLeast(int(f.minItems)))
		}
		var pm []planmodifier.List
		if comp {
			pm = append(pm, listplanmodifier.UseStateForUnknown())
		}
		if f.replace {
			pm = append(pm, listplanmodifier.RequiresReplace())
		}
		elem := attr.Type(types.StringType)
		if f.kind == "ints" {
			elem = types.Int64Type
		}
		return schema.ListAttribute{ElementType: elem, Optional: opt, Required: req, Computed: comp,
			MarkdownDescription: desc, Validators: v, PlanModifiers: pm}
	case "set":
		var v []validator.Set
		if f.re != nil {
			v = append(v, setvalidator.ValueStringsAre(stringvalidator.RegexMatches(f.re, f.reSays)))
		}
		if len(f.enum) > 0 {
			v = append(v, setvalidator.ValueStringsAre(stringvalidator.OneOf(f.enum...)))
		}
		if f.minItems > 0 {
			v = append(v, setvalidator.SizeAtLeast(int(f.minItems)))
		}
		var pm []planmodifier.Set
		if comp {
			pm = append(pm, setplanmodifier.UseStateForUnknown())
		}
		if f.replace {
			pm = append(pm, setplanmodifier.RequiresReplace())
		}
		return schema.SetAttribute{ElementType: types.StringType, Optional: opt, Required: req, Computed: comp,
			MarkdownDescription: desc, Validators: v, PlanModifiers: pm}
	case "object":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		var pm []planmodifier.Object
		if comp {
			pm = append(pm, objectplanmodifier.UseStateForUnknown())
		}
		if f.replace {
			pm = append(pm, objectplanmodifier.RequiresReplace())
		}
		return schema.SingleNestedAttribute{Optional: opt, Required: req, Computed: comp, MarkdownDescription: desc,
			Attributes: sub, PlanModifiers: pm}
	case "objectset":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		return schema.SetNestedAttribute{Optional: opt, Required: req, MarkdownDescription: desc,
			NestedObject: schema.NestedAttributeObject{Attributes: sub}}
	case "objects":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		var v []validator.List
		if f.minItems > 0 {
			v = append(v, listvalidator.SizeAtLeast(int(f.minItems)))
		}
		var pm []planmodifier.List
		if comp {
			pm = append(pm, listplanmodifier.UseStateForUnknown())
		}
		return schema.ListNestedAttribute{Optional: opt, Required: req, Computed: comp, MarkdownDescription: desc,
			Validators: v, PlanModifiers: pm, NestedObject: schema.NestedAttributeObject{Attributes: sub}}
	}
	v := f.stringValidators()
	var pm []planmodifier.String
	if f.replace {
		pm = append(pm, stringplanmodifier.RequiresReplace())
	}
	if comp && len(f.keepUnless) > 0 {
		pm = append(pm, keepUnless{f.keepUnless})
	} else if comp {
		pm = append(pm, stringplanmodifier.UseStateForUnknown())
	}
	return schema.StringAttribute{Optional: opt, Required: req, Computed: comp, MarkdownDescription: desc,
		Validators: v, PlanModifiers: pm}
}

func (f bkField) stringValidators() []validator.String {
	var v []validator.String
	if f.re != nil {
		v = append(v, stringvalidator.RegexMatches(f.re, f.reSays))
	}
	if len(f.enum) > 0 {
		v = append(v, stringvalidator.OneOf(f.enum...))
	}
	if f.nonEmpty {
		v = append(v, stringvalidator.LengthAtLeast(1))
	}
	return v
}

// withDefault: an attribute with the value an omitted one has (dflt) — what the site keeps then, so a field taken
// out of the configuration is set back, not kept.
func (f bkField) withDefault(desc string) schema.Attribute {
	switch f.kind {
	case "bool":
		var pm []planmodifier.Bool
		if f.replace {
			pm = append(pm, boolplanmodifier.RequiresReplace())
		}
		return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(f.dflt.(bool)),
			MarkdownDescription: desc, PlanModifiers: pm}
	case "int":
		var v []validator.Int64
		if f.min != 0 || f.max != 0 {
			v = append(v, int64validator.Between(f.min, f.max))
		}
		return schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(f.dflt.(int64)),
			MarkdownDescription: desc, Validators: v}
	case "set":
		var v []validator.Set
		if f.re != nil {
			v = append(v, setvalidator.ValueStringsAre(stringvalidator.RegexMatches(f.re, f.reSays)))
		}
		return schema.SetAttribute{ElementType: types.StringType, Optional: true, Computed: true,
			Default: setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})), MarkdownDescription: desc,
			Validators: v}
	case "objectset":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		et := f.attrType().(types.SetType).ElemType
		return schema.SetNestedAttribute{Optional: true, Computed: true,
			Default: setdefault.StaticValue(types.SetValueMust(et, []attr.Value{})), MarkdownDescription: desc,
			NestedObject: schema.NestedAttributeObject{Attributes: sub}}
	case "objects":
		sub := map[string]schema.Attribute{}
		for _, s := range f.sub {
			sub[s.name] = s.attribute()
		}
		et := f.attrType().(types.ListType).ElemType
		return schema.ListNestedAttribute{Optional: true, Computed: true,
			Default: listdefault.StaticValue(types.ListValueMust(et, []attr.Value{})), MarkdownDescription: desc,
			NestedObject: schema.NestedAttributeObject{Attributes: sub}}
	}
	var pm []planmodifier.String
	if f.replace {
		pm = append(pm, stringplanmodifier.RequiresReplace())
	}
	return schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(f.dflt.(string)),
		MarkdownDescription: desc, Validators: f.stringValidators(), PlanModifiers: pm}
}

func (f bkField) attrType() attr.Type {
	switch f.kind {
	case "int":
		return types.Int64Type
	case "bool":
		return types.BoolType
	case "list":
		return types.ListType{ElemType: types.StringType}
	case "ints":
		return types.ListType{ElemType: types.Int64Type}
	case "set":
		return types.SetType{ElemType: types.StringType}
	case "object", "objects", "objectset":
		at := map[string]attr.Type{}
		for _, s := range f.sub {
			at[s.name] = s.attrType()
		}
		if f.kind == "objects" {
			return types.ListType{ElemType: types.ObjectType{AttrTypes: at}}
		}
		if f.kind == "objectset" {
			return types.SetType{ElemType: types.ObjectType{AttrTypes: at}}
		}
		return types.ObjectType{AttrTypes: at}
	}
	return types.StringType
}

func (r *seedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keyRE, keyDesc, keySays := r.keyRE, r.keyDesc, r.keySays
	if keyRE == nil {
		keyRE, keySays = backupNameRE, "must be up to 32 lower-case Latin letters, digits and -, a letter first"
		keyDesc = "Up to 32 lower-case Latin letters, digits and `-`, a letter first; " + backupNames + "."
	}
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its `" +
			r.keyName() + "`."},
		r.keyName(): schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: keyDesc,
			Validators: []validator.String{stringvalidator.RegexMatches(keyRE, keySays)}},
	}
	for _, f := range r.fields {
		attrs[f.name] = f.attribute()
	}
	if r.scope != "" {
		attrs[r.scope] = schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: r.scopeDesc,
			Validators: []validator.String{stringvalidator.RegexMatches(r.scopeRE, "must be an instance's name")}}
		attrs["id"] = schema.StringAttribute{Computed: true, PlanModifiers: keepID,
			MarkdownDescription: "`" + r.scope + "/" + r.keyName() + "`."}
	}
	if fl := r.files; fl != nil {
		attrs[fl.attr] = schema.MapAttribute{ElementType: types.StringType, Optional: true,
			MarkdownDescription: fl.desc + " Only the files named here are the resource's: it writes them, removes " +
				"those taken out of the map and leaves the others."}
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
	if s := r.inline; s != nil {
		attrs[s.attr] = schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true,
			MarkdownDescription: s.desc + " Write-only (Terraform 1.11+ or OpenTofu 1.11+): never in the plan or the " +
				"state; sent when the resource is made and when `" + s.version + "` changes.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 20000)}}
		attrs[s.version] = schema.Int64Attribute{Optional: true,
			MarkdownDescription: "Change it (1, 2, …) to send `" + s.attr + "` again."}
		if s.replaces {
			attrs[s.version] = schema.Int64Attribute{Optional: true, PlanModifiers: []planmodifier.Int64{
				int64planmodifier.RequiresReplace()},
				MarkdownDescription: "Change it (1, 2, …) to make it anew with `" + s.attr + "`."}
		}
		setDesc := s.setDesc
		if setDesc == "" {
			setDesc = "Whether the site keeps them (they are never read back)."
		}
		attrs[s.set] = schema.BoolAttribute{Computed: true, MarkdownDescription: setDesc}
	}
	resp.Schema = schema.Schema{MarkdownDescription: r.desc, Attributes: attrs}
}

func (r *seedResource) path(name string) string {
	prefix := r.prefix
	if prefix == "" {
		prefix = "/backup/"
	}
	if r.scope != "" { // «instance/name»
		inst, own, _ := strings.Cut(name, "/")
		return prefix + url.PathEscape(inst) + "/" + r.kind + "/" + url.PathEscape(own)
	}
	return prefix + r.kind + "/" + url.PathEscape(name)
}

// ValidateConfig: a secret only where the type has one; the type's own checks.
func (r *seedResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	if r.check != nil {
		r.check(ctx, req.Config, &resp.Diagnostics)
	}
	if fl := r.files; fl != nil {
		var files types.Map
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(fl.attr), &files)...)
		for p, v := range files.Elements() {
			if s, ok := v.(types.String); ok && known(s) && strings.Contains(s.ValueString(), "\r\n") {
				resp.Diagnostics.AddAttributeError(path.Root(fl.attr).AtMapKey(p), "CRLF line ends",
					"The site keeps "+p+" with LF line ends: give it so (replace(…, \"\\r\\n\", \"\\n\")).")
			}
		}
	}
	if fl := r.files; fl != nil && fl.onlySource != "" {
		var src types.String
		var files types.Map
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("source"), &src)...)
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(fl.attr), &files)...)
		if !files.IsNull() && known(src) && !src.IsNull() && src.ValueString() != fl.onlySource {
			resp.Diagnostics.AddAttributeError(path.Root(fl.attr), "No files for this source",
				fmt.Sprintf("Only %s with `source = \"%s\"` keeps its files in the console: remove %s.", r.title,
					fl.onlySource, fl.attr))
		}
	}
	if s := r.secret; s != nil {
		r.onlyOfType(ctx, req.Config, s.attr, s.onlyType, &resp.Diagnostics)
	}
	if s := r.inline; s != nil && s.onlyType != "" {
		r.onlyOfType(ctx, req.Config, s.attr, s.onlyType, &resp.Diagnostics)
	}
	if s := r.inline; s != nil && s.required {
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(s.attr), &v)...)
		if v.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(s.attr), "Missing "+s.attr,
				fmt.Sprintf("%s is made with its secret: give %s (Terraform 1.11+ or OpenTofu 1.11+).",
					strings.ToUpper(r.title[:1])+r.title[1:], s.attr))
		}
	}
}

// onlyOfType: a write-only attribute only on an object of the type that has it.
func (r *seedResource) onlyOfType(ctx context.Context, cfg getter, attr, onlyType string, diags *diag.Diagnostics) {
	var typ, secret types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("type"), &typ)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root(attr), &secret)...)
	if typ.IsUnknown() || typ.IsNull() || secret.IsNull() || typ.ValueString() == onlyType {
		return
	}
	diags.AddAttributeError(path.Root(attr), "No secret for this type",
		fmt.Sprintf("Only %s of the type «%s» has %s: remove it.", r.title, onlyType, attr))
}

// getter is a plan, a state or a configuration.
type getter interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

type setter interface {
	SetAttribute(ctx context.Context, p path.Path, val any) diag.Diagnostics
}

// body: the object's fields from the plan as the API takes them (a field left out — not sent).
func (r *seedResource) body(ctx context.Context, g getter, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for _, f := range r.fields {
		if f.readOnly || f.createOnly || f.local {
			continue
		}
		if v := fieldValue(ctx, g, path.Root(f.name), f, diags); v != nil {
			out[f.name] = v
		}
	}
	return out
}

// createFields adds the fields sent when the object is made only.
func (r *seedResource) createFields(ctx context.Context, g getter, body map[string]any, diags *diag.Diagnostics) {
	for _, f := range r.fields {
		if f.createOnly {
			if v := fieldValue(ctx, g, path.Root(f.name), f, diags); v != nil {
				body[f.name] = v
			}
		}
	}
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
	case "ints":
		var v types.List
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := []int64{}
		diags.Append(v.ElementsAs(ctx, &out, false)...)
		return out
	case "set":
		var v types.Set
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := []string{}
		diags.Append(v.ElementsAs(ctx, &out, false)...)
		sort.Strings(out) // a set's order is none: sorted, the bodies of the state and the plan compare
		return out
	case "objectset":
		var v types.Set
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := []map[string]any{}
		for _, e := range v.Elements() {
			item := map[string]any{}
			for _, s := range f.sub {
				if x := fieldValue(ctx, g, p.AtSetValue(e).AtName(s.name), s, diags); x != nil {
					item[s.name] = x
				}
			}
			out = append(out, item)
		}
		sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) }) // a set: no order
		return out
	case "objects":
		var v types.List
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		out := []map[string]any{}
		for i := range v.Elements() {
			item := map[string]any{}
			for _, s := range f.sub {
				if x := fieldValue(ctx, g, p.AtListIndex(i).AtName(s.name), s, diags); x != nil {
					item[s.name] = x
				}
			}
			out = append(out, item)
		}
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
	case "set":
		items, ok := v.([]any)
		if v == nil || !ok {
			return types.SetNull(types.StringType)
		}
		out := make([]string, 0, len(items))
		for _, x := range items {
			out = append(out, asString(x))
		}
		s, d := types.SetValueFrom(ctx, types.StringType, out)
		diags.Append(d...)
		return s
	case "ints":
		items, ok := v.([]any)
		if v == nil || !ok {
			return types.ListNull(types.Int64Type)
		}
		out := make([]attr.Value, 0, len(items))
		for _, x := range items {
			out = append(out, asInt64(x))
		}
		l, d := types.ListValue(types.Int64Type, out)
		diags.Append(d...)
		return l
	case "objects":
		ot := f.attrType().(types.ListType).ElemType.(types.ObjectType)
		items, ok := v.([]any)
		if v == nil || !ok {
			return types.ListNull(ot)
		}
		out := make([]attr.Value, 0, len(items))
		for _, x := range items {
			m, _ := x.(map[string]any)
			vals := map[string]attr.Value{}
			for _, s := range f.sub {
				vals[s.name] = attrValue(ctx, s, m[s.name], diags)
			}
			o, d := types.ObjectValue(ot.AttrTypes, vals)
			diags.Append(d...)
			out = append(out, o)
		}
		l, d := types.ListValue(ot, out)
		diags.Append(d...)
		return l
	case "objectset":
		ot := f.attrType().(types.SetType).ElemType.(types.ObjectType)
		items, ok := v.([]any)
		if v == nil || !ok {
			return types.SetNull(ot)
		}
		out := make([]attr.Value, 0, len(items))
		for _, x := range items {
			m, _ := x.(map[string]any)
			vals := map[string]attr.Value{}
			for _, s := range f.sub {
				val := m[s.name]
				if str, isStr := val.(string); isStr && str == "" && !s.required {
					val = nil // the site's "" — not given (a given one is never empty: nonEmpty)
				}
				if list, isList := val.([]any); isList && len(list) == 0 && !s.required {
					val = nil
				}
				vals[s.name] = attrValue(ctx, s, val, diags)
			}
			o, d := types.ObjectValue(ot.AttrTypes, vals)
			diags.Append(d...)
			out = append(out, o)
		}
		s, d := types.SetValue(ot, out)
		diags.Append(d...)
		return s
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

// stateLike is a state being written that is read too (what was planned).
type stateLike interface {
	getter
	setter
}

// read fills the state from the API (the ETag into private); false — the object is gone.
func (r *seedResource) read(ctx context.Context, name string, st stateLike, p private, diags *diag.Diagnostics) bool {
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
	if truthy(got["partial"]) {
		diags.AddError("Cannot read "+r.title+" whole", "The site answers only a part of it: what the automation is "+
			"made of (its variables, Jenkinsfile, parameters, files) needs the privilege cm.run at / for the "+
			"provider's application (Tulpar 1.35, as the console's pages).")
		return true
	}
	if r.flatten != nil {
		r.flatten(got)
	}
	id := asString(got[r.keyName()])
	if r.scope != "" {
		inst, _, _ := strings.Cut(name, "/")
		id = inst + "/" + id
		diags.Append(st.SetAttribute(ctx, path.Root(r.scope), inst)...)
	}
	diags.Append(st.SetAttribute(ctx, path.Root("id"), id)...)
	diags.Append(st.SetAttribute(ctx, path.Root(r.keyName()), asString(got[r.keyName()]))...)
	for _, f := range r.fields {
		if f.createOnly || f.notRead || f.local {
			continue // not read back: as planned
		}
		if items, _ := got[f.name].([]any); f.emptyMeansAll && len(items) == 0 {
			var was types.Set
			if d := st.GetAttribute(ctx, path.Root(f.name), &was); !d.HasError() && known(was) &&
				len(was.Elements()) > 0 {
				continue // «all», named one by one as planned
			}
		}
		diags.Append(st.SetAttribute(ctx, path.Root(f.name), attrValue(ctx, f, got[f.name], diags))...)
	}
	if r.secret != nil {
		diags.Append(st.SetAttribute(ctx, path.Root("secret_set"), truthy(got["secret_set"]))...)
	}
	if r.inline != nil {
		diags.Append(st.SetAttribute(ctx, path.Root(r.inline.set), truthy(got[r.inline.set]))...)
	}
	keepETag(ctx, p, resp.ETag, diags)
	if r.files != nil {
		r.readFiles(ctx, name, st, diags)
	}
	return true
}

// readFiles: the content the site has of each file the state names (one gone — out of the map).
func (r *seedResource) readFiles(ctx context.Context, name string, st stateLike, diags *diag.Diagnostics) {
	var files types.Map
	diags.Append(st.GetAttribute(ctx, path.Root(r.files.attr), &files)...)
	if files.IsNull() || files.IsUnknown() {
		return
	}
	now := map[string]string{}
	for p := range files.Elements() {
		resp, err := r.c.Do(ctx, client.Request{Path: r.path(name) + "/file", Query: url.Values{"path": {p}}})
		if client.IsNotFound(err) {
			continue
		}
		if err != nil {
			fail(diags, "Cannot read a file of "+r.title, err)
			return
		}
		var got struct {
			Content string `json:"content"`
		}
		if err := resp.JSON(&got); err != nil {
			diags.AddError("Cannot read a file of "+r.title, err.Error())
			return
		}
		now[p] = got.Content
	}
	m, d := types.MapValueFrom(ctx, types.StringType, now)
	diags.Append(d...)
	diags.Append(st.SetAttribute(ctx, path.Root(r.files.attr), m)...)
}

// writeFiles: the files of the plan the state lacks or has otherwise written, those of the state the plan leaves
// out removed (a new object: was is null).
func (r *seedResource) writeFiles(ctx context.Context, name string, was, now types.Map, diags *diag.Diagnostics) {
	before, after := map[string]string{}, map[string]string{}
	if !was.IsNull() && !was.IsUnknown() {
		diags.Append(was.ElementsAs(ctx, &before, false)...)
	}
	if !now.IsNull() && !now.IsUnknown() {
		diags.Append(now.ElementsAs(ctx, &after, false)...)
	}
	paths := make([]string, 0, len(after))
	for p := range after {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if old, ok := before[p]; ok && old == after[p] {
			continue
		}
		if _, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(name) + "/file",
			Body: map[string]any{"path": p, "content": after[p]}}); err != nil {
			fail(diags, "Cannot write the file "+p+" of "+r.title, err)
			return
		}
	}
	for p := range before {
		if _, keep := after[p]; keep {
			continue
		}
		_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: r.path(name) + "/file",
			Query: url.Values{"path": {p}}})
		if err != nil && !client.IsNotFound(err) {
			fail(diags, "Cannot remove the file "+p+" of "+r.title, err)
			return
		}
	}
}

// filesOf is the plan's or the state's files.
func (r *seedResource) filesOf(ctx context.Context, g getter, diags *diag.Diagnostics) types.Map {
	var m types.Map
	diags.Append(g.GetAttribute(ctx, path.Root(r.files.attr), &m)...)
	return m
}

// runAfterWrite runs the step after a write (a Puppet environment's deployment); one that failed leaves the
// provider's own fields that ask for it (deploy) unrecorded, so the next plan asks for the step again.
func (r *seedResource) runAfterWrite(ctx context.Context, name string, plan getter, st setter, diags *diag.Diagnostics) {
	var did diag.Diagnostics
	r.afterWrite(ctx, r, name, plan, &did)
	if did.HasError() {
		for _, f := range r.fields {
			if f.local {
				diags.Append(st.SetAttribute(ctx, path.Root(f.name), attrValue(ctx, f, nil, diags))...)
			}
		}
	}
	diags.Append(did...)
}

// warnNotes: the notes of an answer as warnings, when the resource says so.
func (r *seedResource) warnNotes(answer *client.Response, diags *diag.Diagnostics) {
	if !r.notes || answer == nil {
		return
	}
	var said struct {
		Notes []string `json:"notes"`
	}
	if answer.JSON(&said) == nil {
		for _, n := range said.Notes {
			diags.AddWarning("The site's note", n)
		}
	}
}

// send makes a change: an object whose changes run a platform job (waits) waits for the job.
func (r *seedResource) send(ctx context.Context, req client.Request) error {
	_, err := r.sendResp(ctx, req)
	return err
}

func (r *seedResource) sendResp(ctx context.Context, req client.Request) (*client.Response, error) {
	if r.waits {
		resp, _, err := r.c.Change(ctx, req)
		return resp, err
	}
	return r.c.Do(ctx, req)
}

// withInline adds the inline write-only field of the configuration to a body, when it has one.
func (r *seedResource) withInline(ctx context.Context, cfg getter, body map[string]any, diags *diag.Diagnostics) {
	var s types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root(r.inline.attr), &s)...)
	if !s.IsNull() && !s.IsUnknown() {
		body[r.inline.field] = s.ValueString()
	}
}

func (r *seedResource) name(ctx context.Context, g getter, diags *diag.Diagnostics) string {
	var n types.String
	diags.Append(g.GetAttribute(ctx, path.Root(r.keyName()), &n)...)
	if r.scope != "" {
		var s types.String
		diags.Append(g.GetAttribute(ctx, path.Root(r.scope), &s)...)
		return s.ValueString() + "/" + n.ValueString()
	}
	return n.ValueString()
}

// writeSecret: the write-only secret of the configuration, when it has one.
func (r *seedResource) writeSecret(ctx context.Context, cfg getter, name string, diags *diag.Diagnostics) {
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

func (r *seedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	name := r.name(ctx, req.Plan, &resp.Diagnostics)
	body := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.noExisting {
		body["existing"] = false
	} else if _, err := r.c.Do(ctx, client.Request{Path: r.path(name)}); err == nil {
		resp.Diagnostics.AddError(strings.ToUpper(r.title[:1])+r.title[1:]+" exists",
			fmt.Sprintf("The site has %s %q already.\n\nImport it: terraform import <address of this resource> %s",
				r.title, name, name))
		return
	}
	if r.inline != nil {
		r.withInline(ctx, req.Config, body, &resp.Diagnostics)
	}
	r.createFields(ctx, req.Plan, body, &resp.Diagnostics)
	if r.prepare != nil {
		r.prepare(name, body)
	}
	// the state stays null until the object is made: a refused create records nothing — a recorded one would be
	// tainted, and the next apply would delete the site's object of that name (made outside this configuration)
	answer, err := r.sendResp(ctx, client.Request{Method: "PUT", Path: r.path(name), Body: body})
	r.warnNotes(answer, &resp.Diagnostics)
	if err != nil {
		if client.CodeOf(err) == "exists" {
			if _, got := r.c.Do(ctx, client.Request{Path: r.path(name)}); client.IsNotFound(got) {
				names := r.names
				if names == "" {
					names = backupNames
				}
				resp.Diagnostics.AddError("The name is taken", fmt.Sprintf("%s\n\nAnother object of the site has "+
					"the name %q: %s.", err, name, names))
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
	if r.files != nil {
		planned := r.filesOf(ctx, req.Plan, &resp.Diagnostics)
		r.writeFiles(ctx, name, types.MapNull(types.StringType), planned, &resp.Diagnostics)
		if resp.Diagnostics.HasError() { // made, its files not: none recorded — the next apply writes them
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.files.attr),
				types.MapNull(types.StringType))...)
		}
	}
	if r.afterWrite != nil && !resp.Diagnostics.HasError() {
		r.runAfterWrite(ctx, name, req.Plan, &resp.State, &resp.Diagnostics)
	}
	r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics)
}

// inlineChanged: the version of the inline write-only field differs between the state and the plan.
func (r *seedResource) inlineChanged(ctx context.Context, req resource.UpdateRequest, diags *diag.Diagnostics) bool {
	if r.inline == nil {
		return false
	}
	var was, now types.Int64
	diags.Append(req.State.GetAttribute(ctx, path.Root(r.inline.version), &was)...)
	diags.Append(req.Plan.GetAttribute(ctx, path.Root(r.inline.version), &now)...)
	return !was.Equal(now)
}

func (r *seedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	name := r.name(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
	}
}

func (r *seedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	name := r.name(ctx, req.Plan, &resp.Diagnostics)
	body := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	resend := r.inlineChanged(ctx, req, &resp.Diagnostics)
	if r.changed(ctx, req, &resp.Diagnostics) || resend {
		if !r.noExisting {
			body["existing"] = true
		}
		if resend {
			r.withInline(ctx, req.Config, body, &resp.Diagnostics)
		}
		if r.prepare != nil {
			r.prepare(name, body)
		}
		answer, err := r.sendResp(ctx, client.Request{Method: "PUT", Path: r.path(name), Body: body,
			IfMatch: etagOf(ctx, req.Private)})
		r.warnNotes(answer, &resp.Diagnostics)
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
	if r.files != nil {
		was, now := r.filesOf(ctx, req.State, &resp.Diagnostics), r.filesOf(ctx, req.Plan, &resp.Diagnostics)
		var wrote diag.Diagnostics
		r.writeFiles(ctx, name, was, now, &wrote)
		if wrote.HasError() { // the files as before: the next apply writes them again
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.files.attr), was)...)
		}
		resp.Diagnostics.Append(wrote...)
	}
	if r.afterWrite != nil && !resp.Diagnostics.HasError() {
		r.runAfterWrite(ctx, name, req.Plan, &resp.State, &resp.Diagnostics)
	}
	r.read(ctx, name, &resp.State, resp.Private, &resp.Diagnostics) // the object's fields as the API has them now
}

// changed: the object's own fields differ between the state and the plan (a new secret's version alone writes only
// the secret).
func (r *seedResource) changed(ctx context.Context, req resource.UpdateRequest, diags *diag.Diagnostics) bool {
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

func (r *seedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	name := r.name(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var query url.Values
	if r.confirm {
		query = url.Values{"confirm": {name}} // destroying it is the confirmation
	}
	answer, err := r.sendResp(ctx, client.Request{Method: "DELETE", Path: r.path(name), Query: query,
		IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete "+r.title, err)
		return
	}
	r.warnNotes(answer, &resp.Diagnostics)
	if err == nil && r.deleteSays != "" && answer != nil {
		var said struct {
			Message string `json:"message"`
		}
		_ = answer.JSON(&said)
		resp.Diagnostics.AddWarning(r.deleteSays, said.Message)
	}
}

func (r *seedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	key := req.ID
	if r.scope != "" {
		inst, own, ok := strings.Cut(req.ID, "/")
		if !ok || inst == "" || own == "" {
			resp.Diagnostics.AddError("Bad import ID", fmt.Sprintf("Import %s as `%s/<%s>`.", r.title, r.scope,
				r.keyName()))
			return
		}
		key = own
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.scope), inst)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.keyName()), key)...)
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
