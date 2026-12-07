// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The singletons of 1.37.0 (the settings, on-call duty, GSM, the source of updates) are read whole with their ETag
// and changed whole: what the configuration leaves out is sent as the site has it now, a secret only when it is
// written — when the resource is made or the version beside it changes.

// versionChanged: the version of a write-only value differs between the state and the plan.
func versionChanged(ctx context.Context, state, plan getter, version string, diags *diag.Diagnostics) bool {
	var was, now types.Int64
	diags.Append(state.GetAttribute(ctx, path.Root(version), &was)...)
	diags.Append(plan.GetAttribute(ctx, path.Root(version), &now)...)
	return !was.Equal(now)
}

// configString: a write-only string of the configuration (null when it is not given).
func configString(ctx context.Context, cfg getter, attr string, diags *diag.Diagnostics) types.String {
	var s types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root(attr), &s)...)
	return s
}

// secretOrNil: a write-only value as the API takes it — the value, or nil (removed) when empty or not given.
func secretOrNil(s types.String) any {
	if s.IsNull() || s.IsUnknown() || s.ValueString() == "" {
		return nil
	}
	return s.ValueString()
}

// keepUnlessWritten plans a computed attribute that only a write changes (which secrets the site keeps): the state's
// value while none of the versions (and none of the strings named, such as the section) changes; unknown on a create
// or a write.
type keepUnlessWritten struct{ versions, strings []string }

func (k keepUnlessWritten) Description(context.Context) string {
	return "the state's value until a write-only value is written again"
}
func (k keepUnlessWritten) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }

func (k keepUnlessWritten) same(ctx context.Context, state tfsdk.State, plan tfsdk.Plan, diags *diag.Diagnostics) bool {
	if state.Raw.IsNull() || plan.Raw.IsNull() {
		return false
	}
	for _, v := range k.versions {
		if versionChanged(ctx, state, plan, v, diags) {
			return false
		}
	}
	for _, a := range k.strings {
		var was, now types.String
		diags.Append(state.GetAttribute(ctx, path.Root(a), &was)...)
		diags.Append(plan.GetAttribute(ctx, path.Root(a), &now)...)
		if !was.Equal(now) {
			return false
		}
	}
	return true
}

func (k keepUnlessWritten) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.PlanValue.IsUnknown() && !req.StateValue.IsNull() && k.same(ctx, req.State, req.Plan, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (k keepUnlessWritten) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.PlanValue.IsUnknown() && !req.StateValue.IsNull() && k.same(ctx, req.State, req.Plan, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

// keepList and keepObject are keepString's twins for a nested list or object: unchanged, the state's value.
type keepList struct{}
type keepObject struct{}

func (keepList) Description(context.Context) string               { return "the state's value while unchanged" }
func (k keepList) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }
func (keepList) PlanModifyList(_ context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

func (keepObject) Description(context.Context) string               { return "the state's value while unchanged" }
func (k keepObject) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }
func (keepObject) PlanModifyObject(_ context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

// keepMap: unchanged, a map keeps the state's value.
type keepMap struct{}

func (keepMap) Description(context.Context) string               { return "the state's value while unchanged" }
func (k keepMap) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }
func (keepMap) PlanModifyMap(_ context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

// keepSet: unchanged, a set keeps the state's value.
type keepSet struct{}

func (keepSet) Description(context.Context) string               { return "the state's value while unchanged" }
func (k keepSet) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }
func (keepSet) PlanModifySet(_ context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

// matching is a string validator by a pattern with the provider's own words.
type matching struct {
	re   *regexp.Regexp
	what string
}

func (m matching) Description(context.Context) string             { return m.what }
func (m matching) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (m matching) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || m.re.MatchString(req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Not "+m.what, req.Path.String()+": "+m.what+".")
}

// jsonText validates a JSON text.
type jsonText struct{}

func (jsonText) Description(context.Context) string               { return "a JSON text" }
func (j jsonText) MarkdownDescription(ctx context.Context) string { return j.Description(ctx) }
func (jsonText) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || json.Valid([]byte(req.ConfigValue.ValueString())) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Not JSON", req.Path.String()+": a JSON text is expected "+
		"(jsonencode({ … }) writes one).")
}

// rfc3339 validates a moment in RFC 3339 (2026-12-24T09:00:00Z, 2026-12-24T14:00:00+05:00).
type rfc3339 struct{}

func (rfc3339) Description(context.Context) string               { return "a moment in RFC 3339" }
func (r rfc3339) MarkdownDescription(ctx context.Context) string { return r.Description(ctx) }
func (rfc3339) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Not a moment", req.Path.String()+": a moment in RFC 3339 "+
			"is expected (2026-12-24T09:00:00Z).")
	}
}

// sameMoment: two RFC 3339 texts name one moment.
func sameMoment(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}

// momentOf: a moment of the API (seconds since the epoch, or a text) in RFC 3339 (UTC).
func momentOf(v any) types.String {
	switch x := v.(type) {
	case float64:
		return types.StringValue(time.Unix(int64(x), 0).UTC().Format(time.RFC3339))
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return types.StringValue(time.Unix(int64(f), 0).UTC().Format(time.RFC3339))
		}
	case string:
		return types.StringValue(x)
	}
	return types.StringNull()
}
