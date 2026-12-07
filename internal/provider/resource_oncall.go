// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	resources = append(resources, func() resource.Resource { return &oncallResource{base: needing("oncall")} })
}

// oncallResource is the site's on-call duty («Дежурство»): one per site; destroying it leaves the duty as it is.
type oncallResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &oncallResource{}
	_ resource.ResourceWithValidateConfig = &oncallResource{}
)

var (
	phoneRE = regexp.MustCompile(`^\+?[0-9*#]{2,32}$`)
	hhmmRE  = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	dateRE  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	userRE  = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
)

func (r *oncallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_oncall"
}

func (r *oncallResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepS := []planmodifier.String{keepString{}}
	keepI := []planmodifier.Int64{keepInt64{}}
	keepB := []planmodifier.Bool{keepBool{}}
	account := stringvalidator.RegexMatches(userRE, "an account of the console: login@realm")
	resp.Schema = schema.Schema{
		MarkdownDescription: "The site's on-call duty («Дежурство»): who is on duty, their rotations and " +
			"overrides, the escalation and the PBX. Saved whole, with the page's checks (a person the console does " +
			"not know, a member not on duty are refused, naming them). What the configuration leaves out stays as " +
			"the site has it — the overrides above all: a vacation set in the console survives an apply that does " +
			"not name the overrides. Destroying the resource leaves the duty as it is. Rights: «Дежурство» " +
			"(oncall.manage) at «/»; the licence's function «дежурство».",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`oncall`."},
			"enabled": optBool("The duty works: alerts wake the people on duty."),
			"people": schema.SetNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Set{keepSet{}},
				Validators:    []validator.Set{setvalidator.SizeAtMost(200)},
				MarkdownDescription: "The people on duty. A field left out is the site's default: no phone, Telegram, " +
					"calls and SMS on.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"user": schema.StringAttribute{Required: true, Validators: []validator.String{account},
						MarkdownDescription: "The console's account: `ivanov@corp`; EVI's own — `<login>@evi`."},
					"phone": schema.StringAttribute{Optional: true,
						Validators: []validator.String{matching{phoneRE, "a phone as the site keeps it: digits, «+» " +
							"first, «*», «#» — 2 to 32, without spaces or dashes"}},
						MarkdownDescription: "The phone for calls and SMS: `+77011234567`."},
					"telegram": schema.BoolAttribute{Optional: true, MarkdownDescription: "Wake them in Telegram (on)."},
					"call":     schema.BoolAttribute{Optional: true, MarkdownDescription: "Call them (on)."},
					"sms":      schema.BoolAttribute{Optional: true, MarkdownDescription: "Send them SMS (on)."},
				}}},
			"rotations": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{keepList{}},
				Validators:    []validator.List{listvalidator.SizeAtMost(10)},
				MarkdownDescription: "The rotations, in order (an override that names none is the first one's). A " +
					"field left out is the site's default: a week from Monday 09:00, since 2026-01-05.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{Required: true, Validators: []validator.String{
						stringvalidator.LengthBetween(1, 40)}, MarkdownDescription: "Its name, up to 40 characters."},
					"members": schema.ListAttribute{Required: true, ElementType: types.StringType,
						Validators: []validator.List{listvalidator.SizeAtLeast(1),
							listvalidator.ValueStringsAre(account)},
						MarkdownDescription: "Its members in their order, each among `people`."},
					"period": schema.StringAttribute{Optional: true,
						Validators:          []validator.String{stringvalidator.OneOf("day", "week")},
						MarkdownDescription: "A shift lasts a `day` or a `week`."},
					"handover": schema.StringAttribute{Optional: true,
						Validators:          []validator.String{matching{hhmmRE, "a time HH:MM"}},
						MarkdownDescription: "The shift changes at HH:MM."},
					"weekday": schema.Int64Attribute{Optional: true,
						Validators:          []validator.Int64{int64validator.Between(1, 7)},
						MarkdownDescription: "A week's shift changes on this day: 1 (Monday) … 7 (Sunday)."},
					"start": schema.StringAttribute{Optional: true,
						Validators:          []validator.String{matching{dateRE, "a date YYYY-MM-DD"}},
						MarkdownDescription: "The first shift's day, YYYY-MM-DD."},
				}}},
			"overrides": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{keepList{}},
				Validators:    []validator.List{listvalidator.SizeAtMost(200)},
				MarkdownDescription: "Who stands in for the rotation, when. Left out — the site's (a vacation set in " +
					"the console stays); `[]` — none.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"rotation": schema.StringAttribute{Optional: true,
						MarkdownDescription: "The rotation (left out — the first one)."},
					"user": schema.StringAttribute{Required: true, Validators: []validator.String{account},
						MarkdownDescription: "Who stands in, among `people`."},
					"from": schema.StringAttribute{Required: true, Validators: []validator.String{rfc3339{}},
						MarkdownDescription: "From, RFC 3339: `2026-12-24T09:00:00Z`."},
					"to": schema.StringAttribute{Required: true, Validators: []validator.String{rfc3339{}},
						MarkdownDescription: "Until, RFC 3339."},
				}}},
			"policy": schema.SingleNestedAttribute{Optional: true, Computed: true,
				PlanModifiers:       []planmodifier.Object{keepObject{}},
				MarkdownDescription: "The escalation. What it leaves out stays as the site has it.",
				Attributes: map[string]schema.Attribute{
					"severities": schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType,
						PlanModifiers: []planmodifier.List{keepList{}},
						Validators: []validator.List{listvalidator.ValueStringsAre(stringvalidator.OneOf("critical",
							"warning"))},
						MarkdownDescription: "What wakes them: `critical` always, `warning` too if named."},
					"warnings": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
						Validators:          []validator.String{stringvalidator.OneOf("never", "working_hours")},
						MarkdownDescription: "Warnings wake them `never` or in `working_hours`."},
					"working_hours": schema.SingleNestedAttribute{Optional: true, Computed: true,
						PlanModifiers: []planmodifier.Object{keepObject{}}, MarkdownDescription: "The working hours.",
						Attributes: map[string]schema.Attribute{
							"days": schema.ListAttribute{Optional: true, Computed: true, ElementType: types.Int64Type,
								PlanModifiers: []planmodifier.List{keepList{}},
								Validators: []validator.List{listvalidator.ValueInt64sAre(int64validator.Between(1, 7)),
									listvalidator.UniqueValues()},
								MarkdownDescription: "The days, 1 (Monday) … 7, in ascending order."},
							"from": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
								Validators:          []validator.String{matching{hhmmRE, "a time HH:MM"}},
								MarkdownDescription: "From HH:MM."},
							"to": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
								Validators:          []validator.String{matching{hhmmRE, "a time HH:MM"}},
								MarkdownDescription: "To HH:MM."},
						}},
					"levels": schema.ListNestedAttribute{Optional: true, Computed: true,
						PlanModifiers:       []planmodifier.List{keepList{}},
						Validators:          []validator.List{listvalidator.SizeBetween(1, 8)},
						MarkdownDescription: "The levels of the escalation, each later than the one before.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"after_min": schema.Int64Attribute{Required: true,
								Validators:          []validator.Int64{int64validator.Between(0, 1440)},
								MarkdownDescription: "After so many minutes without an answer."},
							"who": schema.StringAttribute{Required: true, Validators: []validator.String{
								stringvalidator.OneOf("primary", "secondary", "everyone")},
								MarkdownDescription: "Whom: `primary`, `secondary` or `everyone`."},
							"via": schema.ListAttribute{Required: true, ElementType: types.StringType,
								Validators: []validator.List{listvalidator.SizeAtLeast(1), listvalidator.ValueStringsAre(
									stringvalidator.OneOf("telegram", "call", "sms"))},
								MarkdownDescription: "How: `telegram`, `call`, `sms`."},
						}}},
					"repeat_min": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
						Validators:          []validator.Int64{int64validator.Between(1, 120)},
						MarkdownDescription: "Repeat the message every so many minutes (1–120)."},
					"cycles": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
						Validators:          []validator.Int64{int64validator.Between(1, 10)},
						MarkdownDescription: "Rounds of the escalation (1–10)."},
				}},
			"sip": schema.SingleNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Object{keepObject{}},
				MarkdownDescription: "The PBX that calls (SIP). What it leaves out stays as the site has it; its " +
					"password — `sip_password_wo`.",
				Attributes: map[string]schema.Attribute{
					"enabled": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
						MarkdownDescription: "Calls through the PBX."},
					"pbx": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
						MarkdownDescription: "The PBX: a name or an address."},
					"port": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
						Validators:          []validator.Int64{int64validator.Between(1, 65535)},
						MarkdownDescription: "Its port (5060)."},
					"user": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
						MarkdownDescription: "The account on the PBX."},
					"domain": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
						MarkdownDescription: "Its domain (empty — the PBX's)."},
					"ring_s": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
						Validators:          []validator.Int64{int64validator.Between(10, 120)},
						MarkdownDescription: "Wait for an answer so many seconds (10–120)."},
					"repeat": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
						Validators:          []validator.Int64{int64validator.Between(1, 5)},
						MarkdownDescription: "Repeat the message so many times in a call (1–5)."},
				}},
			"sip_password_wo": schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 128)},
				MarkdownDescription: "The PBX's password. Write-only (Terraform 1.11+ or OpenTofu 1.11+): never in " +
					"the plan or the state; written when the resource is made and when `sip_password_wo_version` " +
					"changes — a new version without it removes the password."},
			"sip_password_wo_version": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "Change it (1, 2, …) to write `sip_password_wo` again."},
			"sip_password_set": schema.BoolAttribute{Computed: true,
				PlanModifiers:       []planmodifier.Bool{keepUnlessWritten{versions: []string{"sip_password_wo_version"}}},
				MarkdownDescription: "Whether the site keeps the PBX's password (it is never read back)."},
		},
	}
}

// ValidateConfig: what the site would keep otherwise than written — a weekday of a day's shift (none), EVI's own
// accounts in another spelling (read as «@evi») — is refused before the plan.
func (r *oncallResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var people types.Set
	var rotations, overrides types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("people"), &people)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("rotations"), &rotations)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("overrides"), &overrides)...)
	if resp.Diagnostics.HasError() {
		return
	}
	spelled := func(at path.Path, user types.String) {
		if known(user) && strings.HasSuffix(user.ValueString(), "@pve") {
			resp.Diagnostics.AddAttributeError(at, "Write EVI's accounts as @evi",
				"The site reads EVI's own accounts as <login>@evi: "+strings.TrimSuffix(user.ValueString(), "@pve")+
					"@evi.")
		}
	}
	if known(people) {
		var ps []personModel
		resp.Diagnostics.Append(people.ElementsAs(ctx, &ps, true)...)
		for _, p := range ps {
			spelled(path.Root("people"), p.User)
		}
	}
	if known(rotations) {
		var rs []rotationModel
		resp.Diagnostics.Append(rotations.ElementsAs(ctx, &rs, true)...)
		for i, rot := range rs {
			at := path.Root("rotations").AtListIndex(i)
			if rot.Period.ValueString() == "day" && known(rot.Weekday) {
				resp.Diagnostics.AddAttributeError(at.AtName("weekday"), "A day's shift has no weekday",
					"The site keeps a weekday only for a week's shift: leave weekday out of a day's.")
			}
			if known(rot.Members) {
				for j, m := range rot.Members.Elements() {
					if s, ok := m.(types.String); ok {
						spelled(at.AtName("members").AtListIndex(j), s)
					}
				}
			}
		}
	}
	if known(overrides) {
		var os []overrideModel
		resp.Diagnostics.Append(overrides.ElementsAs(ctx, &os, true)...)
		for i, o := range os {
			spelled(path.Root("overrides").AtListIndex(i).AtName("user"), o.User)
		}
	}
}

// get reads the settings whole and keeps their ETag.
func (r *oncallResource) get(ctx context.Context, p private, diags *diag.Diagnostics) map[string]any {
	resp, err := r.c.Do(ctx, client.Request{Path: "/oncall/settings"})
	if err != nil {
		fail(diags, "Cannot read the on-call duty", err)
		return nil
	}
	var got map[string]any
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read the on-call duty", err)
		return nil
	}
	if p != nil {
		keepETag(ctx, p, resp.ETag, diags)
	}
	return got
}

// read sets the model from the site, beside what the model held.
func (r *oncallResource) read(ctx context.Context, m *oncallModel, p private, diags *diag.Diagnostics) {
	got := r.get(ctx, p, diags)
	if got == nil {
		return
	}
	var people []personModel
	var rotations []rotationModel
	var overrides []overrideModel
	if known(m.People) {
		diags.Append(m.People.ElementsAs(ctx, &people, false)...)
	}
	if known(m.Rotations) {
		diags.Append(m.Rotations.ElementsAs(ctx, &rotations, false)...)
	}
	if known(m.Overrides) {
		diags.Append(m.Overrides.ElementsAs(ctx, &overrides, false)...)
	}
	site, _ := got["people"].(map[string]any)
	rots := jsonList(got["rotations"])
	first := ""
	if len(rots) > 0 {
		f, _ := rots[0].(map[string]any)
		first = asString(f["name"])
	}
	pol, _ := got["policy"].(map[string]any)
	sip, _ := got["sip"].(map[string]any)
	m.ID = types.StringValue("oncall")
	m.Enabled = types.BoolValue(truthy(got["enabled"]))
	m.People = peopleOf(ctx, site, people, diags)
	m.Rotations = rotationsOf(ctx, rots, rotations, diags)
	m.Overrides = overridesOf(ctx, jsonList(got["overrides"]), overrides, first, diags)
	m.Policy = policyOf(ctx, pol, diags)
	m.Sip = sipOf(ctx, sip, diags)
	m.SipPasswordSet = types.BoolValue(truthy(sip["password_set"]))
	m.SipPasswordWO = types.StringNull()
}

// put saves the settings whole: the site's as they are now, with the plan's put over them.
func (r *oncallResource) put(ctx context.Context, m oncallModel, password *any, etag string, diags *diag.Diagnostics) {
	cur := r.get(ctx, nil, diags)
	if cur == nil {
		return
	}
	body := map[string]any{"enabled": cur["enabled"], "people": cur["people"], "rotations": cur["rotations"],
		"overrides": cur["overrides"]}
	if known(m.Enabled) {
		body["enabled"] = m.Enabled.ValueBool()
	}
	if known(m.People) {
		var people []personModel
		diags.Append(m.People.ElementsAs(ctx, &people, false)...)
		out := map[string]any{}
		for _, p := range people {
			out[p.User.ValueString()] = personJSON(p)
		}
		body["people"] = out
	}
	if known(m.Rotations) {
		var rotations []rotationModel
		diags.Append(m.Rotations.ElementsAs(ctx, &rotations, false)...)
		out := []any{}
		for _, rot := range rotations {
			out = append(out, rotationJSON(ctx, rot, diags))
		}
		body["rotations"] = out
	}
	if known(m.Overrides) {
		var overrides []overrideModel
		diags.Append(m.Overrides.ElementsAs(ctx, &overrides, false)...)
		out := []any{}
		for _, o := range overrides {
			out = append(out, overrideJSON(o))
		}
		body["overrides"] = out
	}
	pol, _ := cur["policy"].(map[string]any)
	sip, _ := cur["sip"].(map[string]any)
	body["policy"] = policyJSON(ctx, m.Policy, pol, diags)
	body["sip"] = sipJSON(ctx, m.Sip, sip, diags)
	if password != nil {
		body["sip_password"] = *password
	}
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/oncall/settings", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the on-call duty", err)
	}
}

func (r *oncallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m oncallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var password *any
	if pw := configString(ctx, req.Config, "sip_password_wo", &resp.Diagnostics); !pw.IsNull() {
		v := secretOrNil(pw)
		password = &v
	}
	r.get(ctx, resp.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, m, password, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *oncallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m oncallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *oncallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m oncallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var password *any
	if versionChanged(ctx, req.State, req.Plan, "sip_password_wo_version", &resp.Diagnostics) {
		v := secretOrNil(configString(ctx, req.Config, "sip_password_wo", &resp.Diagnostics))
		password = &v
	}
	r.put(ctx, m, password, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete leaves the duty as it is.
func (r *oncallResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}

func (r *oncallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "oncall" {
		resp.Diagnostics.AddError("Bad import id", "the site has one on-call duty: import it as «oncall»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "oncall")...)
}
