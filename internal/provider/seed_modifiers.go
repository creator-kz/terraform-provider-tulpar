// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// keepUnless keeps the state's value of a computed field the configuration leaves out — unless one of the named
// fields (strings) changes: the site then works it out anew (a VDI pool's refresh after its assignment, its first VMID
// after its cluster), and the plan says «known after apply» instead of a value the site would not keep.
type keepUnless struct{ others []string }

func (k keepUnless) Description(context.Context) string {
	return "the state's value while " + strings.Join(k.others, ", ") + " stay as they are"
}

func (k keepUnless) MarkdownDescription(ctx context.Context) string { return k.Description(ctx) }

// moved: one of the fields differs between the state and the plan (or is not known yet).
func (k keepUnless) moved(ctx context.Context, plan, state getter, diags *diag.Diagnostics) bool {
	for _, o := range k.others {
		var p, s types.String
		diags.Append(plan.GetAttribute(ctx, path.Root(o), &p)...)
		diags.Append(state.GetAttribute(ctx, path.Root(o), &s)...)
		if p.IsUnknown() || !p.Equal(s) {
			return true
		}
	}
	return false
}

func (k keepUnless) PlanModifyString(ctx context.Context, req planmodifier.StringRequest,
	resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.StateValue.IsNull() || !req.PlanValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	if !k.moved(ctx, req.Plan, req.State, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

func (k keepUnless) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request,
	resp *planmodifier.Int64Response) {
	if req.State.Raw.IsNull() || req.StateValue.IsNull() || !req.PlanValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	if !k.moved(ctx, req.Plan, req.State, &resp.Diagnostics) {
		resp.PlanValue = req.StateValue
	}
}

// falseOnly: a flag the site keeps only when it is false (a VDI station that is off) — true is as not given, and a
// configured true would never be read back.
type falseOnly struct{}

func (falseOnly) Description(context.Context) string {
	return "only false: true is the same as leaving it out"
}

func (v falseOnly) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (falseOnly) ValidateBool(_ context.Context, req validator.BoolRequest, resp *validator.BoolResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || !req.ConfigValue.ValueBool() {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Leave it out instead",
		"Only false is written: true is the default (leave the attribute out).")
}
