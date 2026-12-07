// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The on-call settings between the API's JSON and Terraform: a field of a person or of a rotation that the
// configuration left out stays null while the site keeps its default (a phone "", Telegram, a call and SMS on; a
// week from Monday 09:00 since 2026-01-05); the overrides' moments as the configuration wrote them while they name
// the site's moment.

type oncallModel struct {
	ID                   types.String `tfsdk:"id"`
	Enabled              types.Bool   `tfsdk:"enabled"`
	People               types.Set    `tfsdk:"people"`
	Rotations            types.List   `tfsdk:"rotations"`
	Overrides            types.List   `tfsdk:"overrides"`
	Policy               types.Object `tfsdk:"policy"`
	Sip                  types.Object `tfsdk:"sip"`
	SipPasswordWO        types.String `tfsdk:"sip_password_wo"`
	SipPasswordWOVersion types.Int64  `tfsdk:"sip_password_wo_version"`
	SipPasswordSet       types.Bool   `tfsdk:"sip_password_set"`
}

type personModel struct {
	User     types.String `tfsdk:"user"`
	Phone    types.String `tfsdk:"phone"`
	Telegram types.Bool   `tfsdk:"telegram"`
	Call     types.Bool   `tfsdk:"call"`
	SMS      types.Bool   `tfsdk:"sms"`
}

type rotationModel struct {
	Name     types.String `tfsdk:"name"`
	Members  types.List   `tfsdk:"members"`
	Period   types.String `tfsdk:"period"`
	Handover types.String `tfsdk:"handover"`
	Weekday  types.Int64  `tfsdk:"weekday"`
	Start    types.String `tfsdk:"start"`
}

type overrideModel struct {
	Rotation types.String `tfsdk:"rotation"`
	User     types.String `tfsdk:"user"`
	From     types.String `tfsdk:"from"`
	To       types.String `tfsdk:"to"`
}

type levelModel struct {
	AfterMin types.Int64  `tfsdk:"after_min"`
	Who      types.String `tfsdk:"who"`
	Via      types.List   `tfsdk:"via"`
}

type workingHoursModel struct {
	Days types.List   `tfsdk:"days"`
	From types.String `tfsdk:"from"`
	To   types.String `tfsdk:"to"`
}

type policyModel struct {
	Severities   types.List   `tfsdk:"severities"`
	Warnings     types.String `tfsdk:"warnings"`
	WorkingHours types.Object `tfsdk:"working_hours"`
	Levels       types.List   `tfsdk:"levels"`
	RepeatMin    types.Int64  `tfsdk:"repeat_min"`
	Cycles       types.Int64  `tfsdk:"cycles"`
}

type sipModel struct {
	Enabled types.Bool   `tfsdk:"enabled"`
	PBX     types.String `tfsdk:"pbx"`
	Port    types.Int64  `tfsdk:"port"`
	User    types.String `tfsdk:"user"`
	Domain  types.String `tfsdk:"domain"`
	RingS   types.Int64  `tfsdk:"ring_s"`
	Repeat  types.Int64  `tfsdk:"repeat"`
}

var (
	listOfStr      = types.ListType{ElemType: types.StringType}
	intList        = types.ListType{ElemType: types.Int64Type}
	personTypes    = map[string]attr.Type{"user": types.StringType, "phone": types.StringType, "telegram": types.BoolType, "call": types.BoolType, "sms": types.BoolType}
	rotationTypes  = map[string]attr.Type{"name": types.StringType, "members": listOfStr, "period": types.StringType, "handover": types.StringType, "weekday": types.Int64Type, "start": types.StringType}
	overrideTypes  = map[string]attr.Type{"rotation": types.StringType, "user": types.StringType, "from": types.StringType, "to": types.StringType}
	levelTypes     = map[string]attr.Type{"after_min": types.Int64Type, "who": types.StringType, "via": listOfStr}
	workHoursTypes = map[string]attr.Type{"days": intList, "from": types.StringType, "to": types.StringType}
	policyTypes    = map[string]attr.Type{"severities": listOfStr, "warnings": types.StringType, "working_hours": types.ObjectType{AttrTypes: workHoursTypes}, "levels": types.ListType{ElemType: types.ObjectType{AttrTypes: levelTypes}}, "repeat_min": types.Int64Type, "cycles": types.Int64Type}
	sipTypes       = map[string]attr.Type{"enabled": types.BoolType, "pbx": types.StringType, "port": types.Int64Type, "user": types.StringType, "domain": types.StringType, "ring_s": types.Int64Type, "repeat": types.Int64Type}
)

// The site's defaults of a person's and a rotation's fields (ozek/oncall.py, check).
const (
	defaultPeriod   = "week"
	defaultHandover = "09:00"
	defaultWeekday  = 1
	defaultStart    = "2026-01-05"
)

// keptOrNull: the site's value, or null where the configuration left the field out and the site keeps its default.
func keptOrNull(was types.String, site any, dflt string) types.String {
	s := asString(site)
	if was.IsNull() && s == dflt {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func keptBoolOrNull(was types.Bool, site any, dflt bool) types.Bool {
	b := truthy(site)
	if was.IsNull() && b == dflt {
		return types.BoolNull()
	}
	return types.BoolValue(b)
}

// peopleOf: the site's people (user → fields) beside the state's (prior: by user).
func peopleOf(ctx context.Context, site map[string]any, prior []personModel, diags *diag.Diagnostics) types.Set {
	was := map[string]personModel{}
	for _, p := range prior {
		was[p.User.ValueString()] = p
	}
	out := []personModel{}
	for _, u := range keysOf(site) {
		f, _ := site[u].(map[string]any)
		w, ok := was[u]
		if !ok {
			w = personModel{Phone: types.StringNull(), Telegram: types.BoolNull(), Call: types.BoolNull(),
				SMS: types.BoolNull()}
		}
		out = append(out, personModel{User: types.StringValue(u), Phone: keptOrNull(w.Phone, f["phone"], ""),
			Telegram: keptBoolOrNull(w.Telegram, f["telegram"], true), Call: keptBoolOrNull(w.Call, f["call"], true),
			SMS: keptBoolOrNull(w.SMS, f["sms"], true)})
	}
	s, d := types.SetValueFrom(ctx, types.ObjectType{AttrTypes: personTypes}, out)
	diags.Append(d...)
	return s
}

// rotationsOf: the site's rotations beside the state's (prior: by name).
func rotationsOf(ctx context.Context, site []any, prior []rotationModel, diags *diag.Diagnostics) types.List {
	was := map[string]rotationModel{}
	for _, r := range prior {
		was[r.Name.ValueString()] = r
	}
	out := []rotationModel{}
	for _, x := range site {
		f, _ := x.(map[string]any)
		name := asString(f["name"])
		w, ok := was[name]
		if !ok {
			w = rotationModel{Period: types.StringNull(), Handover: types.StringNull(), Weekday: types.Int64Null(),
				Start: types.StringNull()}
		}
		members := []string{}
		for _, m := range jsonList(f["members"]) {
			members = append(members, asString(m))
		}
		weekday := types.Int64Null()
		if f["weekday"] != nil {
			weekday = asInt64(f["weekday"])
			if w.Weekday.IsNull() && weekday.ValueInt64() == defaultWeekday {
				weekday = types.Int64Null()
			}
		}
		out = append(out, rotationModel{Name: types.StringValue(name), Members: strListOf(ctx, members, diags),
			Period: keptOrNull(w.Period, f["period"], defaultPeriod), Handover: keptOrNull(w.Handover, f["handover"],
				defaultHandover), Weekday: weekday, Start: keptOrNull(w.Start, f["start"], defaultStart)})
	}
	l, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: rotationTypes}, out)
	diags.Append(d...)
	return l
}

// overridesOf: the site's overrides beside the state's (prior: by position); a rotation left out is the first one.
func overridesOf(ctx context.Context, site []any, prior []overrideModel, first string, diags *diag.Diagnostics) types.List {
	out := []overrideModel{}
	for i, x := range site {
		f, _ := x.(map[string]any)
		w := overrideModel{Rotation: types.StringNull(), From: types.StringNull(), To: types.StringNull()}
		if i < len(prior) {
			w = prior[i]
		}
		moment := func(was types.String, v any) types.String {
			got := momentOf(v)
			if !was.IsNull() && !was.IsUnknown() && sameMoment(was.ValueString(), got.ValueString()) {
				return was
			}
			return got
		}
		out = append(out, overrideModel{Rotation: keptOrNull(w.Rotation, f["rotation"], first),
			User: types.StringValue(asString(f["user"])), From: moment(w.From, f["from"]), To: moment(w.To, f["to"])})
	}
	l, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: overrideTypes}, out)
	diags.Append(d...)
	return l
}

// policyOf: the site's escalation policy.
func policyOf(ctx context.Context, f map[string]any, diags *diag.Diagnostics) types.Object {
	sev := []string{}
	for _, s := range jsonList(f["severities"]) {
		sev = append(sev, asString(s))
	}
	wh, _ := f["working_hours"].(map[string]any)
	days := []int64{}
	for _, d := range jsonList(wh["days"]) {
		days = append(days, asInt64(d).ValueInt64())
	}
	dl, d := types.ListValueFrom(ctx, types.Int64Type, days)
	diags.Append(d...)
	levels := []levelModel{}
	for _, x := range jsonList(f["levels"]) {
		lv, _ := x.(map[string]any)
		via := []string{}
		for _, v := range jsonList(lv["via"]) {
			via = append(via, asString(v))
		}
		levels = append(levels, levelModel{AfterMin: asInt64(lv["after_min"]), Who: types.StringValue(asString(lv["who"])),
			Via: strListOf(ctx, via, diags)})
	}
	ll, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: levelTypes}, levels)
	diags.Append(d...)
	return objectOf(ctx, policyTypes, policyModel{Severities: strListOf(ctx, sev, diags),
		Warnings: types.StringValue(asString(f["warnings"])),
		WorkingHours: objectOf(ctx, workHoursTypes, workingHoursModel{Days: dl, From: types.StringValue(asString(wh["from"])),
			To: types.StringValue(asString(wh["to"]))}, diags),
		Levels: ll, RepeatMin: asInt64(f["repeat_min"]), Cycles: asInt64(f["cycles"])}, diags)
}

// sipOf: the site's PBX (without its password).
func sipOf(ctx context.Context, f map[string]any, diags *diag.Diagnostics) types.Object {
	return objectOf(ctx, sipTypes, sipModel{Enabled: types.BoolValue(truthy(f["enabled"])),
		PBX: types.StringValue(asString(f["pbx"])), Port: asInt64(f["port"]), User: types.StringValue(asString(f["user"])),
		Domain: types.StringValue(asString(f["domain"])), RingS: asInt64(f["ring_s"]), Repeat: asInt64(f["repeat"])},
		diags)
}

// jsonList: a list of the API's JSON (anything else — none).
func jsonList(v any) []any {
	l, _ := v.([]any)
	return l
}

// strListOf: a list of strings (empty — an empty list, not null).
func strListOf(ctx context.Context, in []string, diags *diag.Diagnostics) types.List {
	l, d := types.ListValueFrom(ctx, types.StringType, append([]string{}, in...))
	diags.Append(d...)
	return l
}

// --- to the API ---

func personJSON(p personModel) map[string]any {
	out := map[string]any{}
	if known(p.Phone) {
		out["phone"] = p.Phone.ValueString()
	}
	for k, v := range map[string]types.Bool{"telegram": p.Telegram, "call": p.Call, "sms": p.SMS} {
		if known(v) {
			out[k] = v.ValueBool()
		}
	}
	return out
}

func rotationJSON(ctx context.Context, r rotationModel, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{"name": r.Name.ValueString(), "members": strsOf(ctx, r.Members, diags)}
	for k, v := range map[string]types.String{"period": r.Period, "handover": r.Handover, "start": r.Start} {
		if known(v) {
			out[k] = v.ValueString()
		}
	}
	if known(r.Weekday) {
		out["weekday"] = r.Weekday.ValueInt64()
	}
	return out
}

func overrideJSON(o overrideModel) map[string]any {
	out := map[string]any{"user": o.User.ValueString(), "from": o.From.ValueString(), "to": o.To.ValueString()}
	if known(o.Rotation) {
		out["rotation"] = o.Rotation.ValueString()
	}
	return out
}

// policyJSON: the site's policy with what the plan knows of it put over it.
func policyJSON(ctx context.Context, o types.Object, site map[string]any, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for k, v := range site {
		out[k] = v
	}
	var p policyModel
	if !known(o) || !as(ctx, o, &p, diags) {
		return out
	}
	if known(p.Severities) {
		out["severities"] = strsOf(ctx, p.Severities, diags)
	}
	if known(p.Warnings) {
		out["warnings"] = p.Warnings.ValueString()
	}
	if known(p.RepeatMin) {
		out["repeat_min"] = p.RepeatMin.ValueInt64()
	}
	if known(p.Cycles) {
		out["cycles"] = p.Cycles.ValueInt64()
	}
	var wh workingHoursModel
	if known(p.WorkingHours) && as(ctx, p.WorkingHours, &wh, diags) {
		cur, _ := site["working_hours"].(map[string]any)
		next := map[string]any{}
		for k, v := range cur {
			next[k] = v
		}
		if known(wh.Days) {
			var days []int64
			diags.Append(wh.Days.ElementsAs(ctx, &days, false)...)
			next["days"] = days
		}
		if known(wh.From) {
			next["from"] = wh.From.ValueString()
		}
		if known(wh.To) {
			next["to"] = wh.To.ValueString()
		}
		out["working_hours"] = next
	}
	if known(p.Levels) {
		var levels []levelModel
		diags.Append(p.Levels.ElementsAs(ctx, &levels, false)...)
		lv := []any{}
		for _, l := range levels {
			lv = append(lv, map[string]any{"after_min": l.AfterMin.ValueInt64(), "who": l.Who.ValueString(),
				"via": strsOf(ctx, l.Via, diags)})
		}
		out["levels"] = lv
	}
	return out
}

// sipJSON: the site's PBX with what the plan knows of it put over it.
func sipJSON(ctx context.Context, o types.Object, site map[string]any, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for k, v := range site {
		if k != "password_set" {
			out[k] = v
		}
	}
	var s sipModel
	if !known(o) || !as(ctx, o, &s, diags) {
		return out
	}
	if known(s.Enabled) {
		out["enabled"] = s.Enabled.ValueBool()
	}
	for k, v := range map[string]types.String{"pbx": s.PBX, "user": s.User, "domain": s.Domain} {
		if known(v) {
			out[k] = v.ValueString()
		}
	}
	for k, v := range map[string]types.Int64{"port": s.Port, "ring_s": s.RingS, "repeat": s.Repeat} {
		if known(v) {
			out[k] = v.ValueInt64()
		}
	}
	return out
}

// strsOf: a list of strings of the plan (null — none, never a JSON null).
func strsOf(ctx context.Context, l types.List, diags *diag.Diagnostics) []string {
	out := []string{}
	if l.IsNull() || l.IsUnknown() {
		return out
	}
	diags.Append(l.ElementsAs(ctx, &out, false)...)
	return out
}
