// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &licenceKeyResource{base: needing("licence.keys")} })
}

// licenceKeyResource is a licence key the site holds («Лицензия»): loaded from its text, read back by what it says;
// destroying it removes the key.
type licenceKeyResource struct{ base }

var _ resource.ResourceWithImportState = &licenceKeyResource{}

var licenceIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type licenceKeyModel struct {
	ID            types.String `tfsdk:"id"`
	TextWO        types.String `tfsdk:"text_wo"`
	TextWOVersion types.Int64  `tfsdk:"text_wo_version"`
	Customer      types.String `tfsdk:"customer"`
	Type          types.String `tfsdk:"type"`
	Sockets       types.Int64  `tfsdk:"sockets"`
	NotBefore     types.String `tfsdk:"not_before"`
	NotAfter      types.String `tfsdk:"not_after"`
	State         types.String `tfsdk:"state"`
}

func (r *licenceKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_licence_key"
}

// newKeyOnVersion: a new version of the text loads a new key — except after an import (no version in the state).
func newKeyOnVersion(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.StateValue.Equal(req.PlanValue)
}

func (r *licenceKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A licence key of the site («Лицензия»): loaded from its text (checked against the " +
			"vendor's keys and the site's id; refused — by its reason only, never quoting the text) and read back " +
			"by what it says. A new `text_wo_version` loads a new key in its place. Destroying the resource " +
			"removes the key. Rights: «Лицензия» (licence.manage) at «/».",
		Attributes: map[string]schema.Attribute{
			"id": computed("The key's id: `IAC-2026-0001`."),
			"text_wo": schema.StringAttribute{Required: true, Sensitive: true, WriteOnly: true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 65536)},
				MarkdownDescription: "The key's text as the vendor sent it: `file(\"licence.txt\")`. Write-only " +
					"(Terraform 1.11+ or OpenTofu 1.11+): never in the plan or the state."},
			"text_wo_version": schema.Int64Attribute{Optional: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(newKeyOnVersion,
					"a new version loads a new key", "a new version loads a new key")},
				MarkdownDescription: "Change it (1, 2, …) to load the text again as a new key (the old one removed). " +
					"After an import, setting it loads nothing."},
			"customer": computed("The customer the key is for."),
			"type":     computed("`production`, or a test or trial key's type."),
			"sockets": schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "The processor sockets it covers."},
			"not_before": computed("Valid from, YYYY-MM-DD."),
			"not_after":  computed("Valid until, YYYY-MM-DD."),
			"state": schema.StringAttribute{Computed: true, MarkdownDescription: "`active`, `pending` (not yet " +
				"valid), `expired`, `revoked`."},
		},
	}
}

func (r *licenceKeyResource) read(ctx context.Context, m *licenceKeyModel, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: "/licence/keys/" + url.PathEscape(m.ID.ValueString())})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the licence key "+m.ID.ValueString(), err)
		return true
	}
	var got map[string]any
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read the licence key "+m.ID.ValueString(), err)
		return true
	}
	m.Customer, m.Type = types.StringValue(asString(got["customer"])), types.StringValue(asString(got["type"]))
	m.Sockets = asInt64(got["sockets"])
	m.NotBefore, m.NotAfter = types.StringValue(asString(got["not_before"])), types.StringValue(asString(got["not_after"]))
	m.State = types.StringValue(asString(got["state"]))
	m.TextWO = types.StringNull()
	return true
}

func (r *licenceKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m licenceKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	text := configString(ctx, req.Config, "text_wo", &resp.Diagnostics)
	if text.IsNull() || text.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("text_wo"), "No key's text",
			"The key is loaded from its text: give text_wo (Terraform 1.11+ or OpenTofu 1.11+).")
		return
	}
	got, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: "/licence/keys",
		Body: map[string]any{"key_text": text.ValueString()}})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot load the licence key", err)
		return
	}
	id := got.Location[strings.LastIndex(got.Location, "/")+1:]
	if !licenceIDRE.MatchString(id) {
		resp.Diagnostics.AddError("Cannot load the licence key", "the site named no key: "+got.Location)
		return
	}
	m.ID = types.StringValue(id)
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.Diagnostics.AddError("Cannot read the licence key "+id, "the site does not hold it after loading it")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *licenceKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m licenceKeyModel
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

// Update: only the version after an import — nothing to load.
func (r *licenceKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m licenceKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.Diagnostics.AddError("The licence key is gone", "the site no longer holds "+m.ID.ValueString())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *licenceKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m licenceKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE",
		Path: "/licence/keys/" + url.PathEscape(m.ID.ValueString())})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot remove the licence key "+m.ID.ValueString(), err)
	}
}

func (r *licenceKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !licenceIDRE.MatchString(req.ID) {
		resp.Diagnostics.AddError("Bad import id", "the key's id is expected: IAC-2026-0001")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
