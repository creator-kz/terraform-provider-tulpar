// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &settingsResource{base: needing("settings")} })
}

// sectionRE is a section's name as the settings' schema has them.
var sectionRE = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)

// settingsResource is a section of the console's settings: the keys the configuration names; the rest stays as the
// console has it. Destroying it leaves the settings as they are.
type settingsResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &settingsResource{}
	_ resource.ResourceWithValidateConfig = &settingsResource{}
	_ resource.ResourceWithModifyPlan     = &settingsResource{}
)

// settingsKeys: the keys of each section of an API's settings (true — write-only), read once per endpoint.
var settingsKeys sync.Map // endpoint → map[string]map[string]bool

type settingsModel struct {
	ID               types.String  `tfsdk:"id"`
	Section          types.String  `tfsdk:"section"`
	Values           types.Dynamic `tfsdk:"values"`
	SecretsWO        types.Map     `tfsdk:"secrets_wo"`
	SecretsWOVersion types.Int64   `tfsdk:"secrets_wo_version"`
	SecretsSet       types.Set     `tfsdk:"secrets_set"`
}

// sectionRead is a section as the API answers it.
type sectionRead struct {
	Values     map[string]any `json:"values"`
	SecretsSet []string       `json:"secrets_set"`
	Defaults   map[string]any `json:"defaults"`
}

func (r *settingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_settings"
}

func (r *settingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A section of the console's settings («Настройки»): the keys `values` names are kept as " +
			"written; the keys it does not name stay as the console has them; a key taken out of `values` goes back " +
			"to the site's default. The write-only keys (passwords, tokens) are written only through `secrets_wo`. " +
			"Destroying the resource leaves the settings as they are. Rights: «Настройки консоли» " +
			"(settings.manage) at «/». Several resources may share a section, each with keys of its own: their changes " +
			"follow one another, each with the section's ETag as it is then; a managed key changed in the console " +
			"after the plan refuses the apply.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "The section."},
			"section": schema.StringAttribute{Required: true, PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(sectionRE, "a section's name")},
				MarkdownDescription: "The section: `monitor`, `thresholds`, `notify`, `telegram`, `reports`, `ai`, " +
					"`automation`, `skills`, `procedures`, `network`, `ui` (`GET /settings/schema` lists them with " +
					"their keys, types, limits and defaults)."},
			"values": schema.DynamicAttribute{Optional: true,
				MarkdownDescription: "The keys this configuration manages and their values: `{ repeat_hours = 12, " +
					"email = [\"duty@corp.example\"] }`. A key left out is not managed; a key taken out goes back to " +
					"its default. A write-only key is not a value: give it in `secrets_wo`."},
			"secrets_wo": schema.MapAttribute{Optional: true, Sensitive: true, WriteOnly: true,
				ElementType: types.StringType,
				Validators:  []validator.Map{mapvalidator.SizeAtLeast(1)},
				MarkdownDescription: "The section's write-only keys (`smtp_password`, `webhook_token`, `token`): " +
					"written when the resource is made and when `secrets_wo_version` changes; an empty value " +
					"removes the key's secret, a key left out keeps it. Write-only (Terraform 1.11+ or OpenTofu " +
					"1.11+): never in the plan or the state."},
			"secrets_wo_version": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "Change it (1, 2, …) to write `secrets_wo` again."},
			"secrets_set": schema.SetAttribute{Computed: true, ElementType: types.StringType,
				PlanModifiers: []planmodifier.Set{keepUnlessWritten{versions: []string{"secrets_wo_version"},
					strings: []string{"section"}}},
				MarkdownDescription: "The section's write-only keys the site keeps (their values are never read back)."},
		},
	}
}

// ValidateConfig: `values` — an object of keys, none of them null.
func (r *settingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var v types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("values"), &v)...)
	if v.IsNull() || v.IsUnknown() || v.IsUnderlyingValueUnknown() {
		return
	}
	attrs, err := objectAttrs(v)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("values"), "An object of keys is expected",
			"values: "+err.Error()+".")
		return
	}
	for _, k := range keysOf(attrs) {
		if attrs[k].IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("values").AtMapKey(k), "Leave the key out",
				"values."+k+" is null: a key taken out of values goes back to the site's default.")
		}
	}
}

// sectionKeys reads the settings' schema (GET /settings/schema) once: section → key → write-only.
func (r *settingsResource) sectionKeys(ctx context.Context, diags *diag.Diagnostics) map[string]map[string]bool {
	if v, ok := settingsKeys.Load(r.c.Endpoint()); ok {
		return v.(map[string]map[string]bool)
	}
	resp, err := r.c.Do(ctx, client.Request{Path: "/settings/schema"})
	var doc struct {
		Properties map[string]struct {
			Properties map[string]struct {
				WriteOnly bool `json:"writeOnly"`
			} `json:"properties"`
		} `json:"properties"`
	}
	if err == nil {
		err = resp.JSON(&doc)
	}
	if err != nil {
		fail(diags, "Cannot read the settings' schema", err)
		return nil
	}
	out := map[string]map[string]bool{}
	for sec, spec := range doc.Properties {
		out[sec] = map[string]bool{}
		for k, v := range spec.Properties {
			out[sec][k] = v.WriteOnly
		}
	}
	settingsKeys.Store(r.c.Endpoint(), out)
	return out
}

// ModifyPlan: the site's capability; a key the section does not have, or a write-only key among the values, is
// refused before the plan — the plan would show a write-only value in the clear.
func (r *settingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.planNeeds(ctx, req, resp)
	if resp.Diagnostics.HasError() || req.Plan.Raw.IsNull() || r.c == nil {
		return
	}
	var section types.String
	var values types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("section"), &section)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("values"), &values)...)
	if resp.Diagnostics.HasError() || !known(section) || values.IsNull() || values.IsUnknown() ||
		values.IsUnderlyingValueUnknown() {
		return
	}
	attrs, err := objectAttrs(values)
	if err != nil {
		return // ValidateConfig says it
	}
	all := r.sectionKeys(ctx, &resp.Diagnostics)
	if all == nil {
		return
	}
	keys, ok := all[section.ValueString()]
	if !ok {
		resp.Diagnostics.AddAttributeError(path.Root("section"), "No such section", "The console's settings have no "+
			"section "+section.ValueString()+" (GET /settings/schema lists them).")
		return
	}
	for _, k := range keysOf(attrs) {
		writeOnly, has := keys[k]
		at := path.Root("values").AtMapKey(k)
		switch {
		case !has:
			resp.Diagnostics.AddAttributeError(at, "No such key", "The section "+section.ValueString()+" has no "+k+
				" (GET /settings/schema lists its keys).")
		case writeOnly:
			resp.Diagnostics.AddAttributeError(at, "A write-only key among the values", "values."+k+" is "+
				"write-only: give it in secrets_wo (with secrets_wo_version), never in values — a plan shows the "+
				"values in the clear.")
		}
	}
}

func keysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (r *settingsResource) path(section string) string { return "/settings/" + url.PathEscape(section) }

// get reads a section (and, with p, its ETag into p).
func (r *settingsResource) get(ctx context.Context, section string, p *string, diags *diag.Diagnostics) (*sectionRead, bool) {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(section)})
	if err != nil {
		if client.IsNotFound(err) {
			return nil, false
		}
		fail(diags, "Cannot read the settings' section "+section, err)
		return nil, true
	}
	var got sectionRead
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read the settings' section "+section, err)
		return nil, true
	}
	if p != nil {
		*p = resp.ETag
	}
	return &got, true
}

// read sets the state from the site: each managed key's value — the state's own while the site's equals it.
func (r *settingsResource) read(ctx context.Context, m *settingsModel, diags *diag.Diagnostics) bool {
	got, ok := r.get(ctx, m.Section.ValueString(), nil, diags)
	if !ok || got == nil {
		return ok
	}
	m.ID = m.Section
	if !m.Values.IsNull() && !m.Values.IsUnknown() {
		managed, err := objectAttrs(m.Values)
		if err != nil {
			diags.AddError("Cannot read the settings' values", err.Error())
			return true
		}
		out := make(map[string]attr.Value, len(managed))
		for k, was := range managed {
			site, has := got.Values[k]
			if !has {
				continue // a key the section no longer has: planned again, and refused by the site
			}
			if j, err := jsonOfValue(was); err == nil && jsonEqual(j, site) {
				out[k] = was
				continue
			}
			v, err := valueOfJSON(site)
			if err != nil {
				diags.AddError("Cannot read the settings' values", k+": "+err.Error())
				return true
			}
			out[k] = v
		}
		d, err := dynamicObject(out)
		if err != nil {
			diags.AddError("Cannot read the settings' values", err.Error())
			return true
		}
		m.Values = d
	}
	m.SecretsSet = setOfStrings(ctx, got.SecretsSet, diags)
	m.SecretsWO = types.MapNull(types.StringType)
	return true
}

// patch sends the managed keys (a key the state had and the plan has not — null, its default) and the secrets
// to be written.
func (r *settingsResource) patch(ctx context.Context, plan, state *settingsModel, secrets map[string]any,
	etag string, diags *diag.Diagnostics) {
	values := map[string]any{}
	if state != nil && !state.Values.IsNull() && !state.Values.IsUnknown() {
		was, _ := objectAttrs(state.Values)
		for k := range was {
			values[k] = nil
		}
	}
	if !plan.Values.IsNull() {
		now, err := objectAttrs(plan.Values)
		if err != nil {
			diags.AddAttributeError(path.Root("values"), "An object of keys is expected", err.Error())
			return
		}
		for k, v := range now {
			j, err := jsonOfValue(v)
			if err != nil {
				diags.AddAttributeError(path.Root("values").AtMapKey(k), "Cannot send the value", err.Error())
				return
			}
			values[k] = j
		}
	}
	body := map[string]any{}
	if len(values) > 0 {
		body["values"] = values
	}
	if len(secrets) > 0 {
		body["secrets"] = secrets
	}
	if len(body) == 0 {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PATCH", Path: r.path(plan.Section.ValueString()),
		Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the settings' section "+plan.Section.ValueString(), err)
	}
}

// change saves the plan's keys under the section's hold (the changes of several resources of one section follow one
// another), with the section's ETag as it is now; a key the state managed and the console changed since the plan
// refuses the change — the plan the person approved was made of the value it read.
func (r *settingsResource) change(ctx context.Context, plan, state *settingsModel, secrets map[string]any,
	diags *diag.Diagnostics) {
	section := plan.Section.ValueString()
	release, err := hold(ctx, "settings:"+section)
	if err != nil {
		diags.AddError("Cannot save the settings' section "+section, err.Error())
		return
	}
	defer release()
	var etag string
	got, ok := r.get(ctx, section, &etag, diags)
	if diags.HasError() {
		return
	}
	if !ok || got == nil {
		diags.AddAttributeError(path.Root("section"), "No such section",
			"the console's settings have no section "+section+" (GET /settings/schema lists them)")
		return
	}
	if state != nil && known(state.Values) {
		was, _ := objectAttrs(state.Values)
		var moved []string
		for _, k := range keysOf(was) {
			j, err := jsonOfValue(was[k])
			if site, has := got.Values[k]; err == nil && has && !jsonEqual(j, site) {
				moved = append(moved, "values."+k)
			}
		}
		if len(moved) > 0 {
			diags.AddError("Changed since the plan", strings.Join(moved, ", ")+" changed in the console since the "+
				"plan: run plan again to see the change, then apply.")
			return
		}
	}
	r.patch(ctx, plan, state, secrets, etag, diags)
}

// secrets: the write-only keys of the configuration (an empty value — removed).
func (r *settingsResource) secrets(ctx context.Context, cfg getter, diags *diag.Diagnostics) map[string]any {
	var m types.Map
	diags.Append(cfg.GetAttribute(ctx, path.Root("secrets_wo"), &m)...)
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := map[string]any{}
	for k, v := range m.Elements() {
		s, _ := v.(types.String)
		out[k] = secretOrNil(s)
	}
	return out
}

func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m settingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.change(ctx, &m, nil, r.secrets(ctx, req.Config, &resp.Diagnostics), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *settingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m settingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was settingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var secrets map[string]any
	if versionChanged(ctx, req.State, req.Plan, "secrets_wo_version", &resp.Diagnostics) {
		secrets = r.secrets(ctx, req.Config, &resp.Diagnostics)
	}
	r.change(ctx, &m, &was, secrets, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &m, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

// Delete leaves the settings as they are.
func (r *settingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

// ImportState takes the section's values that differ from its defaults (the write-only keys never among them).
func (r *settingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !sectionRE.MatchString(req.ID) {
		resp.Diagnostics.AddError("Bad import id", "the section's name is expected: notify, telegram, …")
		return
	}
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	got, ok := r.get(ctx, req.ID, nil, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !ok || got == nil {
		resp.Diagnostics.AddError("No such section", "the console's settings have no section "+req.ID)
		return
	}
	vals := map[string]attr.Value{}
	for k, v := range got.Values {
		if v == nil || jsonEqual(v, got.Defaults[k]) {
			continue
		}
		val, err := valueOfJSON(v)
		if err != nil {
			resp.Diagnostics.AddError("Cannot import the section", k+": "+err.Error())
			return
		}
		vals[k] = val
	}
	values := types.DynamicNull()
	if len(vals) > 0 {
		d, err := dynamicObject(vals)
		if err != nil {
			resp.Diagnostics.AddError("Cannot import the section", err.Error())
			return
		}
		values = d
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, settingsModel{ID: types.StringValue(req.ID),
		Section: types.StringValue(req.ID), Values: values, SecretsWO: types.MapNull(types.StringType),
		SecretsWOVersion: types.Int64Null(), SecretsSet: setOfStrings(ctx, got.SecretsSet, &resp.Diagnostics)})...)
}
