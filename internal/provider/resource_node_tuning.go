// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &nodeTuningResource{base: needing("tuning")} })
}

var tuningRuleRE = regexp.MustCompile(`^[A-Z][A-Z0-9_-]{1,47}$`)

// nodeTuningResource is the site's node tuning (Tulpar 1.34, the capability «tuning»): the profile and the rules
// enabled or disabled explicitly — one setting a site, applied by the component's platform job; destroying the
// resource leaves them as they are.
type nodeTuningResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &nodeTuningResource{}
	_ resource.ResourceWithValidateConfig = &nodeTuningResource{}
)

type nodeTuningModel struct {
	ID      types.String `tfsdk:"id"`
	Profile types.String `tfsdk:"profile"`
	Enable  types.Set    `tfsdk:"enable"`
	Disable types.Set    `tfsdk:"disable"`
}

func (r *nodeTuningResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_node_tuning"
}

func (r *nodeTuningResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	rules := func(desc string) schema.SetAttribute {
		return schema.SetAttribute{ElementType: types.StringType, Optional: true, Computed: true,
			MarkdownDescription: desc + " Rule ids of Tulpar's catalog or of the nodes' reports (`TUN-NIC-RING`); " +
				"`[]` — none.",
			Validators: []validator.Set{setvalidator.ValueStringsAre(stringvalidator.RegexMatches(tuningRuleRE,
				"must be a rule's id: TUN-…"))},
			PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The site's node tuning: the profile and the rules enabled or disabled explicitly over " +
			"it — one setting a site, applied by the component «Node tuning» (a platform job; it enables the " +
			"component). What the configuration leaves out stays as it acts now. Each change carries the ETag read. " +
			"Destroying the resource leaves the tuning as it is. Needs Tulpar 1.34.0+ and the licence's function " +
			"«tuning».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`tuning`."},
			"profile": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "`keep` (the nodes as they are), `balanced` or `performance`.",
				Validators:          []validator.String{stringvalidator.OneOf("keep", "balanced", "performance")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"enable":  rules("Rules applied whatever the profile says."),
			"disable": rules("Rules never applied, whatever the profile says."),
		},
	}
}

// ValidateConfig: one rule in one list.
func (r *nodeTuningResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var en, dis types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("enable"), &en)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("disable"), &dis)...)
	if !known(en) || !known(dis) {
		return
	}
	on := map[string]bool{}
	for _, s := range stringsOf(ctx, en, &resp.Diagnostics) {
		on[s] = true
	}
	for _, s := range stringsOf(ctx, dis, &resp.Diagnostics) {
		if on[s] {
			resp.Diagnostics.AddAttributeError(path.Root("disable"), "A rule in both lists",
				"The rule "+s+" is both enabled and disabled: keep it in one list.")
		}
	}
}

// read fills the model from the API (the ETag into private).
func (r *nodeTuningResource) read(ctx context.Context, m *nodeTuningModel, p private, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/tuning"})
	if err != nil {
		fail(diags, "Cannot read the node tuning", err)
		return
	}
	var got struct {
		Profile string   `json:"profile"`
		Enable  []string `json:"enable"`
		Disable []string `json:"disable"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the node tuning", err.Error())
		return
	}
	m.ID, m.Profile = types.StringValue("tuning"), types.StringValue(got.Profile)
	m.Enable, m.Disable = setOfAll(ctx, got.Enable, diags), setOfAll(ctx, got.Disable, diags)
	keepETag(ctx, p, resp.ETag, diags)
}

// setOfAll is a set of strings, empty (not null) when there are none: the site reads «none» as `[]`.
func setOfAll(ctx context.Context, in []string, diags *diag.Diagnostics) types.Set {
	if in == nil {
		in = []string{}
	}
	s, d := types.SetValueFrom(ctx, types.StringType, in)
	diags.Append(d...)
	return s
}

// put sends the three whole (`PUT /tuning` replaces them) and waits for the component's job.
func (r *nodeTuningResource) put(ctx context.Context, m nodeTuningModel, etag string, diags *diag.Diagnostics) {
	body := map[string]any{"profile": m.Profile.ValueString(), "enable": stringsOf(ctx, m.Enable, diags),
		"disable": stringsOf(ctx, m.Disable, diags)}
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/tuning", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot change the node tuning", err)
	}
}

func (r *nodeTuningResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m nodeTuningModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var now nodeTuningModel // what the site acts with: it stays for what the configuration leaves out
	r.read(ctx, &now, resp.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(m.Profile) {
		m.Profile = now.Profile
	}
	if !known(m.Enable) {
		m.Enable = now.Enable
	}
	if !known(m.Disable) {
		m.Disable = now.Disable
	}
	r.put(ctx, m, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *nodeTuningResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m nodeTuningModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *nodeTuningResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m nodeTuningModel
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

// Delete leaves the site's tuning as it is.
func (r *nodeTuningResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *nodeTuningResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "tuning" {
		resp.Diagnostics.AddError("Bad import id", "the node tuning is imported as «tuning»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "tuning")...)
}
