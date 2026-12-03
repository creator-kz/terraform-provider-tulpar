// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// base is what every resource has: the API client the provider configured and the capabilities of the site it needs.
type base struct {
	c     *client.Client
	needs []string
}

// needing is a resource's base that needs the capabilities.
func needing(capabilities ...string) base { return base{needs: capabilities} }

// ModifyPlan: a site that cannot do what the resource needs fails the plan, naming the capability and the Tulpar it
// needs — not the apply. A resource with a ModifyPlan of its own calls planNeeds.
func (b *base) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	b.planNeeds(ctx, req, resp)
}

func (b *base) planNeeds(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || b.c == nil || len(b.needs) == 0 {
		return // a destroy; a provider whose configuration is not known yet
	}
	b.ready(ctx, &resp.Diagnostics)
}

func (b *base) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	b.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

// ready: the provider is configured and the site can do what the resource needs (its capabilities).
func (b *base) ready(ctx context.Context, diags *diag.Diagnostics, capabilities ...string) bool {
	if b.c == nil {
		diags.AddError("The provider is not configured", "Configure the provider «tulpar» (endpoint, app, secret).")
		return false
	}
	capabilities = append(append([]string{}, b.needs...), capabilities...)
	if len(capabilities) > 0 {
		if err := b.c.Need(ctx, capabilities...); err != nil {
			diags.AddError("The site cannot do this", err.Error())
			return false
		}
	}
	return true
}

// private holds what a resource keeps between its read and its change outside the state: the ETag read.
type private interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func etagOf(ctx context.Context, p private) string {
	if p == nil {
		return ""
	}
	raw, _ := p.GetKey(ctx, "etag")
	var s string
	if len(raw) > 0 && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func keepETag(ctx context.Context, p private, etag string, diags *diag.Diagnostics) {
	if p == nil || etag == "" {
		return
	}
	raw, _ := json.Marshal(etag)
	diags.Append(p.SetKey(ctx, "etag", raw)...)
}

// fail adds an API error to diags: a stale ETag says to plan again.
func fail(diags *diag.Diagnostics, what string, err error) {
	if client.IsStale(err) {
		diags.AddError(what+": changed since it was read",
			"The object was changed (in the console or by another client) after Terraform read it. Run plan again "+
				"to see the change, then apply.\n\n"+err.Error())
		return
	}
	var te *client.TaskError
	if errors.As(err, &te) {
		diags.AddError(what+": the task failed", err.Error())
		return
	}
	diags.AddError(what, err.Error())
}

// gone: the object is not there any more (deleted outside Terraform): its resource leaves the state.
func gone(ctx context.Context, resp *resource.ReadResponse, err error) bool {
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return true
	}
	return false
}

// split2 parses an import id «a/b» (b may hold «/»).
func split2(id, what string) (string, string, error) {
	a, b, ok := strings.Cut(id, "/")
	if !ok || a == "" || b == "" {
		return "", "", fmt.Errorf("the id %q: %s is expected", id, what)
	}
	return a, b, nil
}

// setOfStrings is a set attribute of strings from a slice (empty → an empty set, not null).
func setOfStrings(ctx context.Context, in []string, diags *diag.Diagnostics) types.Set {
	if in == nil {
		in = []string{}
	}
	v, d := types.SetValueFrom(ctx, types.StringType, in)
	diags.Append(d...)
	return v
}

func stringsOf(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	if s.IsNull() || s.IsUnknown() {
		return out
	}
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	return out
}

// keep* plan an unknown computed value as the state's when the state has one: like UseStateForUnknown, but an
// element new in a list (no value in the state) stays unknown instead of being planned null.
type keepString struct{}
type keepBool struct{}

func (keepString) Description(context.Context) string { return "the state's value while unchanged" }
func (keepString) MarkdownDescription(context.Context) string {
	return "the state's value while unchanged"
}
func (keepString) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}
func (keepBool) Description(context.Context) string { return "the state's value while unchanged" }
func (keepBool) MarkdownDescription(context.Context) string {
	return "the state's value while unchanged"
}
func (keepBool) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.State.Raw.IsNull() && req.PlanValue.IsUnknown() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}
