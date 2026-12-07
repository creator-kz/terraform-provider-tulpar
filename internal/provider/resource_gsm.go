// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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

func init() {
	resources = append(resources, func() resource.Resource { return &gsmResource{base: needing("gsm")} })
}

// gsmResource is the site's GSM («GSM»): the way SMS and calls go (a modem, an SMPP gateway or a provider's HTTP
// API), the numbers of the notifications, the commands by SMS. One per site; destroying it leaves GSM as it is.
type gsmResource struct{ base }

var _ resource.ResourceWithImportState = &gsmResource{}

// gsmSecrets: a secret's field in the API, its write-only attribute and the attribute of its version.
var gsmSecrets = []struct{ field, attr, version string }{
	{"sim_pin", "sim_pin_wo", "sim_pin_wo_version"},
	{"smpp_password", "smpp_password_wo", "smpp_password_wo_version"},
	{"provider_key", "provider_key_wo", "provider_key_wo_version"},
}

var numberRE = regexp.MustCompile(`^\+?[0-9]{3,20}$`)

type gsmModel struct {
	ID                    types.String `tfsdk:"id"`
	Enabled               types.Bool   `tfsdk:"enabled"`
	Backend               types.String `tfsdk:"backend"`
	Modem                 types.Object `tfsdk:"modem"`
	Smpp                  types.Object `tfsdk:"smpp"`
	SmsProvider           types.Object `tfsdk:"sms_provider"`
	NotifyNumbers         types.List   `tfsdk:"notify_numbers"`
	MinSeverity           types.String `tfsdk:"min_severity"`
	Commands              types.Bool   `tfsdk:"commands"`
	MaskAddresses         types.Bool   `tfsdk:"mask_addresses"`
	CountryCode           types.String `tfsdk:"country_code"`
	SimPinWO              types.String `tfsdk:"sim_pin_wo"`
	SimPinWOVersion       types.Int64  `tfsdk:"sim_pin_wo_version"`
	SmppPasswordWO        types.String `tfsdk:"smpp_password_wo"`
	SmppPasswordWOVersion types.Int64  `tfsdk:"smpp_password_wo_version"`
	ProviderKeyWO         types.String `tfsdk:"provider_key_wo"`
	ProviderKeyWOVersion  types.Int64  `tfsdk:"provider_key_wo_version"`
	SecretsSet            types.Set    `tfsdk:"secrets_set"`
}

type modemModel struct {
	Device types.String `tfsdk:"device"`
	Baud   types.Int64  `tfsdk:"baud"`
	Voice  types.Bool   `tfsdk:"voice"`
}

type smppModel struct {
	Host     types.String `tfsdk:"host"`
	Port     types.Int64  `tfsdk:"port"`
	SystemID types.String `tfsdk:"system_id"`
	TLS      types.Bool   `tfsdk:"tls"`
	Source   types.String `tfsdk:"source"`
}

type smsProviderModel struct {
	URL      types.String `tfsdk:"url"`
	Method   types.String `tfsdk:"method"`
	Form     types.Map    `tfsdk:"form"`
	JSONBody types.String `tfsdk:"json_body"`
	Headers  types.Map    `tfsdk:"headers"`
	OkMatch  types.String `tfsdk:"ok_match"`
	Sender   types.String `tfsdk:"sender"`
}

var (
	modemTypes       = map[string]attr.Type{"device": types.StringType, "baud": types.Int64Type, "voice": types.BoolType}
	smppTypes        = map[string]attr.Type{"host": types.StringType, "port": types.Int64Type, "system_id": types.StringType, "tls": types.BoolType, "source": types.StringType}
	smsProviderTypes = map[string]attr.Type{"url": types.StringType, "method": types.StringType, "form": types.MapType{ElemType: types.StringType}, "json_body": types.StringType, "headers": types.MapType{ElemType: types.StringType}, "ok_match": types.StringType, "sender": types.StringType}
)

func (r *gsmResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gsm"
}

func (r *gsmResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepS := []planmodifier.String{keepString{}}
	keepI := []planmodifier.Int64{keepInt64{}}
	keepB := []planmodifier.Bool{keepBool{}}
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS, MarkdownDescription: desc}
	}
	attrs := map[string]schema.Attribute{
		"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`gsm`."},
		"enabled": optBool("SMS and calls go through GSM."),
		"backend": schema.StringAttribute{Optional: true, Computed: true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			Validators:    []validator.String{stringvalidator.OneOf("modem", "smpp", "provider")},
			MarkdownDescription: "The way: a `modem` of the controller, an `smpp` gateway or a `provider`'s HTTP " +
				"API (`sms_provider`)."},
		"modem": schema.SingleNestedAttribute{Optional: true, Computed: true,
			PlanModifiers: []planmodifier.Object{keepObject{}}, MarkdownDescription: "The modem.",
			Attributes: map[string]schema.Attribute{
				"device": str("The device, from the controller's list: `/dev/serial/by-id/…`."),
				"baud": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
					Validators:          []validator.Int64{int64validator.Between(9600, 115200)},
					MarkdownDescription: "The port's speed (9600 … 115200)."},
				"voice": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
					MarkdownDescription: "The modem calls too."},
			}},
		"smpp": schema.SingleNestedAttribute{Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.Object{keepObject{}},
			MarkdownDescription: "The SMPP gateway; its password — `smpp_password_wo`.",
			Attributes: map[string]schema.Attribute{
				"host": str("Its name or address."),
				"port": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
					Validators: []validator.Int64{int64validator.Between(1, 65535)}, MarkdownDescription: "Its port."},
				"system_id": str("The system_id, up to 15 characters."),
				"tls": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
					MarkdownDescription: "Over TLS (without it the site warns: the password goes in the clear)."},
				"source": str("The sender's name or number, up to 20 Latin characters."),
			}},
		"sms_provider": schema.SingleNestedAttribute{Optional: true, Computed: true,
			PlanModifiers: []planmodifier.Object{keepObject{}},
			MarkdownDescription: "The provider's HTTP API (`backend = \"provider\"`); its key — `provider_key_wo`, " +
				"put into the request by `{key}`.",
			Attributes: map[string]schema.Attribute{
				"url": str("Its address, https: `https://sms.example.net/send` (`{number}`, `{text}`, `{key}` are " +
					"put in)."),
				"method": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
					Validators: []validator.String{stringvalidator.OneOf("GET", "POST")}, MarkdownDescription: "GET or POST."},
				"form": schema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType,
					PlanModifiers: []planmodifier.Map{keepMap{}}, MarkdownDescription: "The form's fields."},
				"json_body": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
					Validators: []validator.String{jsonText{}},
					MarkdownDescription: "A JSON body instead of the form: `jsonencode({ to = \"{number}\", text = " +
						"\"{text}\" })`."},
				"headers": schema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType,
					PlanModifiers: []planmodifier.Map{keepMap{}}, MarkdownDescription: "The request's headers."},
				"ok_match": str("A text of the answer that says it was sent."),
				"sender":   str("The sender's name."),
			}},
		"notify_numbers": schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers: []planmodifier.List{keepList{}},
			Validators: []validator.List{listvalidator.SizeAtMost(20), listvalidator.ValueStringsAre(matching{numberRE,
				"a number as the site keeps it: digits, «+» first for an international one — without spaces or " +
					"dashes"})},
			MarkdownDescription: "The numbers the alerts go to by SMS (up to 20): `+77011234567`."},
		"min_severity": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
			Validators:          []validator.String{stringvalidator.OneOf("critical", "warning")},
			MarkdownDescription: "The alerts sent: `critical` or `warning` (and critical)."},
		"commands": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
			MarkdownDescription: "The people on duty manage the alerts by SMS (with their PIN)."},
		"mask_addresses": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
			MarkdownDescription: "Addresses masked in the SMS."},
		"country_code": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
			Validators:          []validator.String{matching{regexp.MustCompile(`^[0-9]{1,3}$`), "a country code: 1 to 3 digits"}},
			MarkdownDescription: "The country's code for numbers without «+» (Kazakhstan — `7`)."},
		"secrets_set": schema.SetAttribute{Computed: true, ElementType: types.StringType,
			PlanModifiers: []planmodifier.Set{keepUnlessWritten{versions: []string{"sim_pin_wo_version",
				"smpp_password_wo_version", "provider_key_wo_version"}}},
			MarkdownDescription: "The secrets the site keeps: `sim_pin`, `smpp_password`, `provider_key` (never read " +
				"back)."},
	}
	for _, s := range gsmSecrets {
		what := map[string]string{"sim_pin": "The SIM card's PIN", "smpp_password": "The SMPP gateway's password",
			"provider_key": "The provider's key"}[s.field]
		attrs[s.attr] = schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true,
			Validators: []validator.String{stringvalidator.LengthBetween(1, 512)},
			MarkdownDescription: what + ". Write-only (Terraform 1.11+ or OpenTofu 1.11+): never in the plan or the " +
				"state; written when the resource is made and when `" + s.version + "` changes — a new version " +
				"without it removes it. It does not follow its address to another host unless written again."}
		attrs[s.version] = schema.Int64Attribute{Optional: true,
			MarkdownDescription: "Change it (1, 2, …) to write `" + s.attr + "` again."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The site's GSM («GSM»): SMS and calls through a modem, an SMPP gateway or a " +
			"provider's HTTP API, the numbers of the notifications, the commands by SMS. Saved whole with the " +
			"page's checks; what the configuration leaves out stays as the site has it. A secret written only; " +
			"it never follows its address to another host unless written again (the site refuses, naming it). " +
			"Destroying the resource leaves GSM as it is. Rights: «GSM» (gsm.manage) at «/»; the licence's " +
			"function «GSM».",
		Attributes: attrs,
	}
}

func (r *gsmResource) get(ctx context.Context, p private, diags *diag.Diagnostics) map[string]any {
	resp, err := r.c.Do(ctx, client.Request{Path: "/gsm/settings"})
	if err != nil {
		fail(diags, "Cannot read GSM", err)
		return nil
	}
	var got map[string]any
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read GSM", err)
		return nil
	}
	if p != nil {
		keepETag(ctx, p, resp.ETag, diags)
	}
	return got
}

func mapOfStrings(ctx context.Context, v any, diags *diag.Diagnostics) types.Map {
	in, _ := v.(map[string]any)
	out := map[string]string{}
	for k, x := range in {
		out[k] = asString(x)
	}
	m, d := types.MapValueFrom(ctx, types.StringType, out)
	diags.Append(d...)
	return m
}

func (r *gsmResource) read(ctx context.Context, m *gsmModel, p private, diags *diag.Diagnostics) {
	got := r.get(ctx, p, diags)
	if got == nil {
		return
	}
	modem, _ := got["modem"].(map[string]any)
	smpp, _ := got["smpp"].(map[string]any)
	prov, _ := got["provider"].(map[string]any)
	var was smsProviderModel
	as(ctx, m.SmsProvider, &was, diags)
	body := types.StringNull()
	if jb := prov["json_body"]; jb != nil {
		var prior any
		if known(was.JSONBody) && json.Unmarshal([]byte(was.JSONBody.ValueString()), &prior) == nil &&
			jsonEqual(prior, jb) {
			body = was.JSONBody
		} else if b, err := json.Marshal(jb); err == nil {
			body = types.StringValue(string(b))
		}
	}
	numbers := []string{}
	for _, n := range jsonList(got["notify_numbers"]) {
		numbers = append(numbers, asString(n))
	}
	m.ID = types.StringValue("gsm")
	m.Enabled, m.Backend = types.BoolValue(truthy(got["enabled"])), types.StringValue(asString(got["backend"]))
	m.Modem = objectOf(ctx, modemTypes, modemModel{Device: types.StringValue(asString(modem["device"])),
		Baud: asInt64(modem["baud"]), Voice: types.BoolValue(truthy(modem["voice"]))}, diags)
	m.Smpp = objectOf(ctx, smppTypes, smppModel{Host: types.StringValue(asString(smpp["host"])),
		Port: asInt64(smpp["port"]), SystemID: types.StringValue(asString(smpp["system_id"])),
		TLS: types.BoolValue(truthy(smpp["tls"])), Source: types.StringValue(asString(smpp["source"]))}, diags)
	m.SmsProvider = objectOf(ctx, smsProviderTypes, smsProviderModel{URL: types.StringValue(asString(prov["url"])),
		Method: types.StringValue(asString(prov["method"])), Form: mapOfStrings(ctx, prov["form"], diags),
		JSONBody: body, Headers: mapOfStrings(ctx, prov["headers"], diags),
		OkMatch: types.StringValue(asString(prov["ok_match"])), Sender: types.StringValue(asString(prov["sender"]))},
		diags)
	m.NotifyNumbers = strListOf(ctx, numbers, diags)
	m.MinSeverity = types.StringValue(asString(got["min_severity"]))
	m.Commands, m.MaskAddresses = types.BoolValue(truthy(got["commands"])), types.BoolValue(truthy(got["mask_addresses"]))
	m.CountryCode = types.StringValue(asString(got["country_code"]))
	set := []string{}
	for _, s := range jsonList(got["secrets_set"]) {
		set = append(set, asString(s))
	}
	m.SecretsSet = setOfStrings(ctx, set, diags)
	m.SimPinWO, m.SmppPasswordWO, m.ProviderKeyWO = types.StringNull(), types.StringNull(), types.StringNull()
}

// overlay: an object of the site with what the plan knows of it put over it.
func overlay(site any, known map[string]any) map[string]any {
	out := map[string]any{}
	if s, ok := site.(map[string]any); ok {
		for k, v := range s {
			out[k] = v
		}
	}
	for k, v := range known {
		out[k] = v
	}
	return out
}

func knownFields(fields map[string]attr.Value, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for k, v := range fields {
		if v == nil || v.IsNull() || v.IsUnknown() {
			continue
		}
		j, err := jsonOfValue(v)
		if err != nil {
			diags.AddError("Cannot send "+k, err.Error())
			continue
		}
		out[k] = j
	}
	return out
}

// put saves GSM whole: the site's settings as they are now, with the plan's put over them, and the secrets given.
func (r *gsmResource) put(ctx context.Context, m gsmModel, secrets map[string]any, etag string, diags *diag.Diagnostics) {
	cur := r.get(ctx, nil, diags)
	if cur == nil {
		return
	}
	delete(cur, "secrets_set")
	delete(cur, "warning")
	top := knownFields(map[string]attr.Value{"enabled": m.Enabled, "backend": m.Backend,
		"notify_numbers": m.NotifyNumbers, "min_severity": m.MinSeverity, "commands": m.Commands,
		"mask_addresses": m.MaskAddresses, "country_code": m.CountryCode}, diags)
	for k, v := range top {
		cur[k] = v
	}
	var mo modemModel
	if as(ctx, m.Modem, &mo, diags) {
		cur["modem"] = overlay(cur["modem"], knownFields(map[string]attr.Value{"device": mo.Device, "baud": mo.Baud,
			"voice": mo.Voice}, diags))
	}
	var sm smppModel
	if as(ctx, m.Smpp, &sm, diags) {
		cur["smpp"] = overlay(cur["smpp"], knownFields(map[string]attr.Value{"host": sm.Host, "port": sm.Port,
			"system_id": sm.SystemID, "tls": sm.TLS, "source": sm.Source}, diags))
	}
	var pr smsProviderModel
	if as(ctx, m.SmsProvider, &pr, diags) {
		fields := knownFields(map[string]attr.Value{"url": pr.URL, "method": pr.Method, "form": pr.Form,
			"headers": pr.Headers, "ok_match": pr.OkMatch, "sender": pr.Sender}, diags)
		if known(pr.JSONBody) {
			var jb any
			if err := json.Unmarshal([]byte(pr.JSONBody.ValueString()), &jb); err != nil {
				diags.AddAttributeError(path.Root("sms_provider").AtName("json_body"), "Not JSON", err.Error())
				return
			}
			fields["json_body"] = jb
		}
		cur["provider"] = overlay(cur["provider"], fields)
	}
	if len(secrets) > 0 {
		cur["secrets"] = secrets
	}
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/gsm/settings", Body: cur,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot save GSM", err)
	}
}

func (r *gsmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m gsmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	secrets := map[string]any{}
	for _, s := range gsmSecrets {
		if v := configString(ctx, req.Config, s.attr, &resp.Diagnostics); !v.IsNull() {
			secrets[s.field] = secretOrNil(v)
		}
	}
	r.get(ctx, resp.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, m, secrets, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *gsmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m gsmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *gsmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m gsmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	secrets := map[string]any{}
	for _, s := range gsmSecrets {
		if versionChanged(ctx, req.State, req.Plan, s.version, &resp.Diagnostics) {
			secrets[s.field] = secretOrNil(configString(ctx, req.Config, s.attr, &resp.Diagnostics))
		}
	}
	r.put(ctx, m, secrets, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete leaves GSM as it is.
func (r *gsmResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}

func (r *gsmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "gsm" {
		resp.Diagnostics.AddError("Bad import id", "the site has one GSM: import it as «gsm»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "gsm")...)
}
