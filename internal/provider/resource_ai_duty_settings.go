// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &aiDutyResource{base: needing("ai")} })
}

// aiDutyResource is the AI on duty's settings: its skills (on or off) and its procedures (on, schedule, channels).
type aiDutyResource struct{ base }

var _ resource.ResourceWithImportState = &aiDutyResource{}

type aiDutyModel struct {
	ID            types.String `tfsdk:"id"`
	SkillsEnabled types.Bool   `tfsdk:"skills_enabled"`
	Skills        types.Map    `tfsdk:"skills"`
	Procedures    types.Map    `tfsdk:"procedures"`
}

var aiProcedureType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"enabled": types.BoolType, "schedule": types.StringType, "telegram": types.BoolType, "mail": types.BoolType}}

func (r *aiDutyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_duty_settings"
}

func (r *aiDutyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	flag := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The settings of the AI on duty of the site (one object): are its skills on, which skills " +
			"run and the procedures — on, their schedule and channels. Only what is named is managed: a skill or a " +
			"procedure not named keeps the site's setting. Destroying it forgets the object and leaves the settings. " +
			"Needs the licence's function «ai».",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`ai-duty`."},
			"skills_enabled": flag("Do the skills of the AI on duty run at all (the console's «Навыки ИИ-дежурного»)."),
			"skills": schema.MapAttribute{ElementType: types.BoolType, Optional: true, Computed: true,
				MarkdownDescription: "Skills by their id (`agent-restart`, `service-restart`, `rootfs-cleanup`, " +
					"`time-resync`, …): `true` — on, `false` — off. Not named — the site's setting stays."},
			"procedures": schema.MapNestedAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Procedures by their id (`patrol`, `digest`, `backup-review`, `capacity`, …). " +
					"Not named — the site's setting stays.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"enabled": flag("The procedure runs on its schedule."),
					"schedule": schema.StringAttribute{Optional: true, Computed: true,
						MarkdownDescription: "When: `daily 07:30`, `weekly mon 08:00`, `every 2h` (5 minutes to 7 days).",
						Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)}},
					"telegram": flag("Its report goes to Telegram."),
					"mail":     flag("Its report goes by mail."),
				}}},
		},
	}
}

// siteSettings is what the site has (GET /ai/duty's «settings», as PUT /ai/duty/settings takes it).
type siteSettings struct {
	SkillsEnabled bool                     `json:"skills_enabled"`
	Skills        map[string]bool          `json:"skills"`
	Procedures    map[string]siteProcedure `json:"procedures"`
}

type siteProcedure struct {
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule"`
	Telegram bool   `json:"telegram"`
	Mail     bool   `json:"mail"`
}

// read puts the site's settings into m: the skills and procedures m names (all of them when m names none).
func (r *aiDutyResource) read(ctx context.Context, m *aiDutyModel, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/ai/duty"})
	if err != nil {
		fail(diags, "Cannot read the AI on duty", err)
		return
	}
	var got struct {
		Settings *siteSettings `json:"settings"`
	}
	if err := resp.JSON(&got); err != nil || got.Settings == nil {
		diags.AddError("Cannot read the AI on duty", "the site does not give its settings (Tulpar 1.38.0 or later)")
		return
	}
	s := got.Settings
	named := func(mv types.Map) map[string]bool {
		if !known(mv) {
			return nil
		}
		out := map[string]bool{}
		for k := range mv.Elements() {
			out[k] = true
		}
		return out
	}
	skills, procs := named(m.Skills), named(m.Procedures)
	sk := map[string]attr.Value{}
	for k, v := range s.Skills {
		if skills == nil || skills[k] {
			sk[k] = types.BoolValue(v)
		}
	}
	pr := map[string]attr.Value{}
	for k, p := range s.Procedures {
		if procs == nil || procs[k] {
			pr[k] = types.ObjectValueMust(aiProcedureType.AttrTypes, map[string]attr.Value{
				"enabled": types.BoolValue(p.Enabled), "schedule": types.StringValue(p.Schedule),
				"telegram": types.BoolValue(p.Telegram), "mail": types.BoolValue(p.Mail)})
		}
	}
	var d diag.Diagnostics
	m.ID, m.SkillsEnabled = types.StringValue("ai-duty"), types.BoolValue(s.SkillsEnabled)
	m.Skills, d = types.MapValue(types.BoolType, sk)
	diags.Append(d...)
	m.Procedures, d = types.MapValue(aiProcedureType, pr)
	diags.Append(d...)
}

// body is what is named: the switch, the skills, the procedures' fields given (the site keeps the rest).
func (r *aiDutyResource) body(ctx context.Context, m aiDutyModel, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{}
	if !m.SkillsEnabled.IsNull() && !m.SkillsEnabled.IsUnknown() {
		body["skills_enabled"] = m.SkillsEnabled.ValueBool()
	}
	if known(m.Skills) {
		sk := map[string]bool{}
		diags.Append(m.Skills.ElementsAs(ctx, &sk, false)...)
		body["skills"] = sk
	}
	if known(m.Procedures) {
		procs := map[string]any{}
		for id, v := range m.Procedures.Elements() {
			o, ok := v.(types.Object)
			if !ok || o.IsNull() || o.IsUnknown() {
				continue
			}
			one := map[string]any{}
			for k, a := range o.Attributes() {
				switch x := a.(type) {
				case types.Bool:
					if !x.IsNull() && !x.IsUnknown() {
						one[k] = x.ValueBool()
					}
				case types.String:
					if !x.IsNull() && !x.IsUnknown() {
						one[k] = x.ValueString()
					}
				}
			}
			procs[id] = one
		}
		body["procedures"] = procs
	}
	return body
}

func (r *aiDutyResource) save(ctx context.Context, plan aiDutyModel, diags *diag.Diagnostics) aiDutyModel {
	body := r.body(ctx, plan, diags)
	if diags.HasError() {
		return plan
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/ai/duty/settings", Body: body}); err != nil {
		fail(diags, "Cannot save the AI on duty's settings", err)
		return plan
	}
	m := plan
	r.read(ctx, &m, diags)
	return m
}

func (r *aiDutyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan aiDutyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	m := r.save(ctx, plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *aiDutyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m aiDutyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *aiDutyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan aiDutyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	m := r.save(ctx, plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

// Delete forgets the object: the AI on duty keeps its settings.
func (r *aiDutyResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}

func (r *aiDutyResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	if req.ID != "ai-duty" {
		resp.Diagnostics.AddError("Bad import id", "the AI on duty's settings are one object: import it as «ai-duty»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "ai-duty")...)
}
