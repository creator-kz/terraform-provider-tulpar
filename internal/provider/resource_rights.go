// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources,
		func() resource.Resource { return &roleResource{} },
		func() resource.Resource { return &bindingResource{base: needing("bindings.ids")} },
		func() resource.Resource { return &appResource{} },
		func() resource.Resource { return &subscriptionResource{} })
}

var (
	keepID  = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace = []planmodifier.String{stringplanmodifier.RequiresReplace()}
)

// --- tulpar_role -----------------------------------------------------------------------------------------------------

type roleResource struct{ base }

type roleModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Title      types.String `tfsdk:"title"`
	Privileges types.Set    `tfsdk:"privileges"`
}

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A role of the platform: a set of privileges (the data source `tulpar_privileges` lists " +
			"them) a binding grants in a scope. Built-in roles are not changed.",
		Attributes: map[string]schema.Attribute{
			"id":    schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its name."},
			"name":  schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The role's name: `Ops`."},
			"title": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "What people read."},
			"privileges": schema.SetAttribute{Required: true, ElementType: types.StringType,
				MarkdownDescription: "Operations' privileges (`vm.power.start`) or the console's groups (`vm.power`)."},
		},
	}
}

func (r *roleResource) path(m roleModel) string {
	return "/roles/" + url.PathEscape(m.Name.ValueString())
}

func (r *roleResource) read(ctx context.Context, m *roleModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the role", err)
		return true
	}
	var got struct {
		Name       string   `json:"name"`
		Title      string   `json:"title"`
		Privileges []string `json:"privileges"`
		Builtin    bool     `json:"builtin"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the role", err.Error())
		return true
	}
	if got.Builtin {
		diags.AddError("A built-in role", fmt.Sprintf("The role %s is built in: it is not managed here.", got.Name))
		return true
	}
	m.ID, m.Name, m.Title = types.StringValue(got.Name), types.StringValue(got.Name), types.StringValue(got.Title)
	m.Privileges = setOfStrings(ctx, got.Privileges, diags)
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *roleResource) put(ctx context.Context, m roleModel, etag string, diags *diag.Diagnostics) {
	body := map[string]any{"title": m.Title.ValueString(), "privileges": stringsOf(ctx, m.Privileges, diags)}
	if _, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(m), Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the role", err)
	}
}

func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if _, err := r.c.Do(ctx, client.Request{Path: r.path(m)}); err == nil {
		resp.Diagnostics.AddError("The role exists", fmt.Sprintf("A role %s is there already: import it.", m.Name.ValueString()))
		return
	}
	r.put(ctx, m, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m roleModel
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

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m roleModel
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

func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the role", err)
	}
}

func (r *roleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// --- tulpar_binding --------------------------------------------------------------------------------------------------

type bindingResource struct{ base }

type bindingModel struct {
	ID      types.String `tfsdk:"id"`
	Subject types.String `tfsdk:"subject"`
	Role    types.String `tfsdk:"role"`
	Scope   types.String `tfsdk:"scope"`
	Note    types.String `tfsdk:"note"`
}

func (r *bindingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_binding"
}

func (r *bindingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A role granted to a subject in a scope. Its id is stable (of the subject, the role and " +
			"the scope); any change makes a new binding.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "«b-…»."},
			"subject": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "`user:ivan@corp`, `group:ops@corp`, `app:terraform`."},
			"role": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The role it grants."},
			"scope": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("/"),
				PlanModifiers: replace,
				MarkdownDescription: "`/`, `/cluster/c1`, `/site/almaty`, `/pool/c1/prod`, `/folder/12`, `/tag/web`, " +
					"`/vm/c1/101`, `/node/evi01`."},
			"note": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				PlanModifiers: replace, MarkdownDescription: "Why it was granted."},
		},
	}
}

func (r *bindingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m bindingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "bindings.ids") {
		return
	}
	body := map[string]any{"subject": m.Subject.ValueString(), "role": m.Role.ValueString(),
		"scope": m.Scope.ValueString()}
	if m.Note.ValueString() != "" {
		body["note"] = m.Note.ValueString()
	}
	out, err := r.c.Do(ctx, client.Request{Method: "POST", Path: "/bindings", Body: body})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot bind the role", err)
		return
	}
	var got struct {
		Binding struct {
			ID string `json:"id"`
		} `json:"binding"`
	}
	if err := out.JSON(&got); err != nil || got.Binding.ID == "" {
		resp.Diagnostics.AddError("Cannot bind the role", fmt.Sprintf("the API gave no id: %s", out.Body))
		return
	}
	m.ID = types.StringValue(got.Binding.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *bindingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m bindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	out, err := r.c.Do(ctx, client.Request{Path: "/bindings/" + url.PathEscape(m.ID.ValueString())})
	if err != nil {
		if !gone(ctx, resp, err) {
			fail(&resp.Diagnostics, "Cannot read the binding", err)
		}
		return
	}
	var got struct {
		ID, Subject, Role, Scope, Note string
	}
	if err := out.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the binding", err.Error())
		return
	}
	m.ID, m.Subject, m.Role = types.StringValue(got.ID), types.StringValue(got.Subject), types.StringValue(got.Role)
	m.Scope, m.Note = types.StringValue(got.Scope), types.StringValue(got.Note)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *bindingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("A binding is not changed", "Every attribute of a binding replaces it.")
}

func (r *bindingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m bindingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: "/bindings/" + url.PathEscape(m.ID.ValueString())})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot remove the binding", err)
	}
}

func (r *bindingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !regexp.MustCompile(`^b-[0-9a-f]{16}$`).MatchString(req.ID) {
		resp.Diagnostics.AddError("Bad import id", "a binding's id «b-…» is expected (GET /api/v1/bindings lists them)")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// --- tulpar_app ------------------------------------------------------------------------------------------------------

type appResource struct{ base }

type appModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Title          types.String `tfsdk:"title"`
	Expires        types.String `tfsdk:"expires"`
	Allow          types.Set    `tfsdk:"allow"`
	Disabled       types.Bool   `tfsdk:"disabled"`
	Certificate    types.String `tfsdk:"certificate"`
	SecretRotation types.String `tfsdk:"secret_rotation"`
	Secret         types.String `tfsdk:"secret"`
}

func (r *appResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (r *appResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An application of the integration API (a monitoring or backup system, a pipeline). Its " +
			"rights are bindings (`tulpar_binding` with subject `app:<name>`). The secret is shown once — it is kept " +
			"in the state (sensitive): keep the state encrypted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its name."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The application's name, as it signs in.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`),
					"2–32 lower-case Latin letters, digits, _ and -, from a letter")}},
			"title": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "What people read; the name when not given."},
			"expires": schema.StringAttribute{Optional: true, MarkdownDescription: "The last day it works, YYYY-MM-DD."},
			"allow": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The addresses or networks it may call from; none — any."},
			"disabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "It cannot sign in."},
			"certificate": schema.StringAttribute{Optional: true,
				MarkdownDescription: "Its client certificate (PEM, by the site's CA): when bound, the application signs " +
					"in with it and its secret."},
			"secret_rotation": schema.StringAttribute{Optional: true,
				MarkdownDescription: "Any value: changing it gives the application a new secret (the old one and its " +
					"tokens stop at once)."},
			"secret": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keepID,
				MarkdownDescription: "Its secret, from its creation or its last rotation (not known after an import)."},
		},
	}
}

func (r *appResource) path(m appModel) string { return "/apps/" + url.PathEscape(m.Name.ValueString()) }

// ModifyPlan: a new secret_rotation makes the secret unknown until the rotation gives the new one.
func (r *appResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("secret_rotation"), &plan)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("secret_rotation"), &state)...)
	if !plan.Equal(state) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("secret"), types.StringUnknown())...)
	}
}

func certSHA256(pemText string) string {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}

func (r *appResource) read(ctx context.Context, m *appModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.path(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the application", err)
		return true
	}
	var got struct {
		Name     string   `json:"name"`
		Title    string   `json:"title"`
		Expires  *string  `json:"expires"`
		Allow    []string `json:"allow"`
		Disabled bool     `json:"disabled"`
		CertSHA  *string  `json:"certificate_sha256"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the application", err.Error())
		return true
	}
	m.ID, m.Name, m.Title = types.StringValue(got.Name), types.StringValue(got.Name), types.StringValue(got.Title)
	m.Expires = types.StringPointerValue(got.Expires)
	m.Allow = setOfStrings(ctx, got.Allow, diags)
	m.Disabled = types.BoolValue(got.Disabled)
	have := ""
	if got.CertSHA != nil {
		have = strings.ToLower(strings.ReplaceAll(*got.CertSHA, ":", ""))
	}
	switch {
	case have == "":
		m.Certificate = types.StringNull()
	case m.Certificate.IsNull() || certSHA256(m.Certificate.ValueString()) != have:
		m.Certificate = types.StringValue("(a certificate bound outside Terraform: sha256 " + have + ")")
	}
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *appResource) patch(ctx context.Context, m appModel, etag string, diags *diag.Diagnostics) {
	body := map[string]any{"title": m.Title.ValueString(), "expires": m.Expires.ValueStringPointer(),
		"allow": stringsOf(ctx, m.Allow, diags), "disabled": m.Disabled.ValueBool()}
	if m.Title.IsUnknown() || m.Title.IsNull() {
		delete(body, "title")
	}
	if _, err := r.c.Do(ctx, client.Request{Method: "PATCH", Path: r.path(m), Body: body, IfMatch: etag}); err != nil {
		fail(diags, "Cannot change the application", err)
	}
}

func (r *appResource) certificate(ctx context.Context, m appModel, diags *diag.Diagnostics) {
	var pemText any
	if !m.Certificate.IsNull() {
		pemText = m.Certificate.ValueString()
	}
	if _, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: r.path(m) + "/certificate",
		Body: map[string]any{"pem": pemText}}); err != nil {
		fail(diags, "Cannot bind the application's certificate", err)
	}
}

func (r *appResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := map[string]any{"name": m.Name.ValueString(), "allow": stringsOf(ctx, m.Allow, &resp.Diagnostics)}
	if !m.Title.IsUnknown() && !m.Title.IsNull() {
		body["title"] = m.Title.ValueString()
	}
	if !m.Expires.IsNull() {
		body["expires"] = m.Expires.ValueString()
	}
	out, err := r.c.Do(ctx, client.Request{Method: "POST", Path: "/apps", Body: body})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot create the application", err)
		return
	}
	var got struct {
		Secret string `json:"secret"`
	}
	if err := out.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot create the application", err.Error())
		return
	}
	m.Secret = types.StringValue(got.Secret)
	if m.Disabled.ValueBool() {
		r.patch(ctx, m, "", &resp.Diagnostics)
	}
	if !m.Certificate.IsNull() {
		r.certificate(ctx, m, &resp.Diagnostics)
	}
	want := m.Certificate
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	if !want.IsNull() && certSHA256(want.ValueString()) != "" {
		m.Certificate = want
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *appResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m appModel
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

func (r *appResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	etag := etagOf(ctx, req.Private)
	if !m.Title.Equal(was.Title) || !m.Expires.Equal(was.Expires) || !m.Allow.Equal(was.Allow) ||
		!m.Disabled.Equal(was.Disabled) {
		r.patch(ctx, m, etag, &resp.Diagnostics)
		etag = ""
	}
	if !m.Certificate.Equal(was.Certificate) {
		r.certificate(ctx, m, &resp.Diagnostics)
	}
	m.Secret = was.Secret
	if !m.SecretRotation.Equal(was.SecretRotation) && !resp.Diagnostics.HasError() {
		out, err := r.c.Do(ctx, client.Request{Method: "POST", Path: r.path(m) + "/secret", Body: map[string]any{},
			IfMatch: etag})
		if err != nil {
			fail(&resp.Diagnostics, "Cannot rotate the application's secret", err)
			return
		}
		var got struct {
			Secret string `json:"secret"`
		}
		if err := out.JSON(&got); err == nil {
			m.Secret = types.StringValue(got.Secret)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	want := m.Certificate
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	if !want.IsNull() && certSHA256(want.ValueString()) != "" {
		m.Certificate = want
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *appResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: r.path(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the application", err)
	}
}

func (r *appResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("secret"), types.StringNull())...)
}

// --- tulpar_event_subscription ---------------------------------------------------------------------------------------

type subscriptionResource struct{ base }

type subscriptionModel struct {
	ID     types.String `tfsdk:"id"`
	URL    types.String `tfsdk:"url"`
	Types  types.Set    `tfsdk:"types"`
	Secret types.String `tfsdk:"secret"`
	State  types.String `tfsdk:"state"`
}

func (r *subscriptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_event_subscription"
}

func (r *subscriptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A webhook of the API's events, owned by the application the provider signs in as. Its " +
			"secret signs the deliveries (HMAC); it is shown once and kept in the state (sensitive).",
		Attributes: map[string]schema.Attribute{
			"id":  schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "The subscription's id."},
			"url": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "https only."},
			"types": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.RequiresReplace(), setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The events: `vm.*`, `task.*`, `alert.*` …; none — every event."},
			"secret": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keepID, MarkdownDescription: "The key of the deliveries' HMAC signatures."},
			"state":  schema.StringAttribute{Computed: true, MarkdownDescription: "`active` or `suspended`."},
		},
	}
}

func (r *subscriptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m subscriptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	body := map[string]any{"url": m.URL.ValueString()}
	if !m.Types.IsNull() && !m.Types.IsUnknown() {
		body["types"] = stringsOf(ctx, m.Types, &resp.Diagnostics)
	}
	out, err := r.c.Do(ctx, client.Request{Method: "POST", Path: "/subscriptions", Body: body})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot subscribe", err)
		return
	}
	var got struct {
		ID     string   `json:"id"`
		URL    string   `json:"url"`
		Types  []string `json:"types"`
		Secret string   `json:"secret"`
		State  string   `json:"state"`
	}
	if err := out.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot subscribe", err.Error())
		return
	}
	m.ID, m.URL, m.Secret, m.State = types.StringValue(got.ID), types.StringValue(got.URL),
		types.StringValue(got.Secret), types.StringValue(got.State)
	m.Types = setOfStrings(ctx, got.Types, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *subscriptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m subscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	out, err := r.c.Do(ctx, client.Request{Path: "/subscriptions/" + url.PathEscape(m.ID.ValueString())})
	if err != nil {
		if !gone(ctx, resp, err) {
			fail(&resp.Diagnostics, "Cannot read the subscription", err)
		}
		return
	}
	var got struct {
		URL   string   `json:"url"`
		Types []string `json:"types"`
		State string   `json:"state"`
	}
	if err := out.JSON(&got); err != nil {
		resp.Diagnostics.AddError("Cannot read the subscription", err.Error())
		return
	}
	m.URL, m.State = types.StringValue(got.URL), types.StringValue(got.State)
	m.Types = setOfStrings(ctx, got.Types, &resp.Diagnostics)
	keepETag(ctx, resp.Private, out.ETag, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *subscriptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("A subscription is not changed", "Its address and types replace it.")
}

func (r *subscriptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m subscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: "/subscriptions/" + url.PathEscape(m.ID.ValueString()),
		IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the subscription", err)
	}
}

func (r *subscriptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
