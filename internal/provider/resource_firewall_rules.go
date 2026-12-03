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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &rulesResource{base: needing("firewall.rules.replace")} })
}

// rulesResource is the whole ordered list of rules of a cluster, a security group, a node or a guest.
type rulesResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &rulesResource{}
	_ resource.ResourceWithValidateConfig = &rulesResource{}
)

type rulesModel struct {
	ID       types.String `tfsdk:"id"`
	Scope    types.String `tfsdk:"scope"`
	Cluster  types.String `tfsdk:"cluster"`
	Group    types.String `tfsdk:"group"`
	Node     types.String `tfsdk:"node"`
	VMID     types.Int64  `tfsdk:"vmid"`
	Rule     types.List   `tfsdk:"rule"`
	Platform types.Bool   `tfsdk:"platform"`
}

func (m rulesModel) where() placeIn {
	return placeIn{Scope: m.Scope, Cluster: m.Cluster, Group: m.Group, Node: m.Node, VMID: m.VMID}
}

type ruleModel struct {
	Type    types.String `tfsdk:"type"`
	Action  types.String `tfsdk:"action"`
	Group   types.String `tfsdk:"group"`
	Macro   types.String `tfsdk:"macro"`
	Iface   types.String `tfsdk:"iface"`
	Source  types.String `tfsdk:"source"`
	Dest    types.String `tfsdk:"dest"`
	Proto   types.String `tfsdk:"proto"`
	Dport   types.String `tfsdk:"dport"`
	Sport   types.String `tfsdk:"sport"`
	Log     types.String `tfsdk:"log"`
	Comment types.String `tfsdk:"comment"`
	Enable  types.Bool   `tfsdk:"enable"`
}

// the rule's fields besides type, action, group and enable, as the API names them
var ruleFields = []string{"macro", "iface", "source", "dest", "proto", "dport", "sport", "log", "comment"}

func (x ruleModel) fields() map[string]types.String {
	return map[string]types.String{"macro": x.Macro, "iface": x.Iface, "source": x.Source, "dest": x.Dest,
		"proto": x.Proto, "dport": x.Dport, "sport": x.Sport, "log": x.Log, "comment": x.Comment}
}

var ruleTypes = map[string]attr.Type{"type": types.StringType, "action": types.StringType, "group": types.StringType,
	"macro": types.StringType, "iface": types.StringType, "source": types.StringType, "dest": types.StringType,
	"proto": types.StringType, "dport": types.StringType, "sport": types.StringType, "log": types.StringType,
	"comment": types.StringType, "enable": types.BoolType}

func (r *rulesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_rules"
}

func (r *rulesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := placeAttrs([]string{"cluster", "group", "node", "vm", "container"},
		"Whose rules: `cluster`, `group` (a security group), `node`, `vm` or `container`.")
	attrs["id"] = schema.StringAttribute{Computed: true, PlanModifiers: keepID,
		MarkdownDescription: "`cluster/c1`, `group/c1/web`, `node/evi01`, `vm/c1/101`, `container/c1/200`."}
	str := func(desc string) schema.Attribute {
		return schema.StringAttribute{Optional: true, MarkdownDescription: desc,
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)}}
	}
	attrs["rule"] = schema.ListNestedAttribute{Required: true,
		MarkdownDescription: "The rules in their order — the whole list: a rule added in the console shows as a " +
			"change, the next apply removes it. A cluster's rule of the platform's group stands first and is not here " +
			"(see `platform`).",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{Required: true,
				MarkdownDescription: "`in`, `out`, `forward` (a cluster's and a node's) or `group` (applies a security " +
					"group; not in a security group's own list).",
				Validators: []validator.String{stringvalidator.OneOf("in", "out", "forward", "group")}},
			"action": schema.StringAttribute{Optional: true, MarkdownDescription: "`ACCEPT`, `DROP` or `REJECT` " +
				"(every type but `group`).", Validators: []validator.String{stringvalidator.OneOf("ACCEPT", "DROP", "REJECT")}},
			"group":  str("The security group a `group` rule applies."),
			"macro":  str("A macro of EVI (`SSH`, `HTTPS` …)."),
			"iface":  str("An interface: a guest's `net0`, a node's `vmbr0`."),
			"source": str("An address, a network, `+ipset` or an alias."),
			"dest":   str("An address, a network, `+ipset` or an alias."),
			"proto":  str("`tcp`, `udp`, `icmp` …"),
			"dport":  str("Ports: `22`, `80,443`, `8000:8100` (with `proto` or `macro`)."),
			"sport":  str("Source ports (with `proto` or `macro`)."),
			"log": schema.StringAttribute{Optional: true, MarkdownDescription: "A log level; no log — leave it out.",
				Validators: []validator.String{stringvalidator.OneOf("emerg", "alert", "crit", "err", "warning",
					"notice", "info", "debug")}},
			"comment": schema.StringAttribute{Optional: true, Validators: comment(true),
				MarkdownDescription: "One line of up to 200 characters."},
			"enable": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "The rule acts (default); false — kept, off."},
		}}}
	attrs["platform"] = schema.BoolAttribute{Optional: true, Computed: true, Validators: []validator.Bool{onlyTrue{}},
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		MarkdownDescription: "A cluster's: the rule of the platform's group stands first, outside `rule` (it lets the " +
			"platform's nodes and networks, the console, the API and the VDI gateways in). `true` — the provider puts " +
			"it there (`POST …/platform`) when it is not: a cluster's inbound policy other than `ACCEPT` needs it. " +
			"Destroying the resource leaves it."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The whole ordered list of firewall rules of a cluster, a security group, a node or a " +
			"guest — written in one change (`PUT …/rules`) under the list's ETag: a list changed since Terraform read " +
			"it is not overwritten. Destroying the resource empties the list.",
		Attributes: attrs}
}

func (r *rulesResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m rulesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.where().check(&resp.Diagnostics)
	scope := m.Scope.ValueString()
	if !m.Platform.IsNull() && !m.Scope.IsUnknown() && scope != "cluster" {
		resp.Diagnostics.AddAttributeError(path.Root("platform"), "Only a cluster's",
			"The rule of the platform's group stands first in a cluster's rules only.")
	}
	var rules []ruleModel
	if m.Rule.IsNull() || m.Rule.IsUnknown() || m.Rule.ElementsAs(ctx, &rules, false).HasError() {
		return // what is not known yet the API checks
	}
	for i, x := range rules {
		checkRule(path.Root("rule").AtListIndex(i), x, scope, m.Scope.IsUnknown(), &resp.Diagnostics)
	}
}

// checkRule reports at plan what the API would refuse (or keep otherwise than written) in a rule.
func checkRule(at path.Path, x ruleModel, scope string, scopeUnknown bool, diags *diag.Diagnostics) {
	if x.Type.IsUnknown() {
		return
	}
	t := x.Type.ValueString()
	if !scopeUnknown {
		switch {
		case scope == "group" && (t == "group" || t == "forward"):
			diags.AddAttributeError(at.AtName("type"), "Not in a security group",
				"A security group's own rules are `in` or `out`.")
		case t == "forward" && scope != "cluster" && scope != "node":
			diags.AddAttributeError(at.AtName("type"), "Only a cluster's or a node's",
				"`forward` rules are a cluster's and a node's.")
		}
	}
	if t == "group" {
		if x.Group.IsNull() {
			diags.AddAttributeError(at.AtName("group"), "A group rule needs its group",
				"type = \"group\" applies a security group: set group.")
		}
		if !x.Action.IsNull() {
			diags.AddAttributeError(at.AtName("action"), "A group rule has no action",
				"The security group's own rules decide: remove action.")
		}
		for k, v := range x.fields() {
			if k != "iface" && k != "comment" && !v.IsNull() {
				diags.AddAttributeError(at.AtName(k), "Not of a group rule",
					"A group rule takes group, iface, comment and enable: remove "+k+".")
			}
		}
		return
	}
	if x.Action.IsNull() {
		diags.AddAttributeError(at.AtName("action"), "A rule needs its action", "Set action: ACCEPT, DROP or REJECT.")
	}
	if !x.Group.IsNull() {
		diags.AddAttributeError(at.AtName("group"), "Only a group rule's",
			"group is for type = \"group\": remove it, or make the rule a group rule.")
	}
	if (!x.Dport.IsNull() || !x.Sport.IsNull()) && x.Proto.IsNull() && x.Macro.IsNull() {
		diags.AddAttributeError(at.AtName("proto"), "Ports need a protocol", "Set proto (tcp, udp) or macro.")
	}
}

func (r *rulesResource) body(ctx context.Context, m rulesModel, diags *diag.Diagnostics) map[string]any {
	var rules []ruleModel
	diags.Append(m.Rule.ElementsAs(ctx, &rules, false)...)
	out := []map[string]any{}
	for i, x := range rules {
		checkRule(path.Root("rule").AtListIndex(i), x, m.Scope.ValueString(), false, diags)
		b := map[string]any{"type": x.Type.ValueString(), "enable": x.Enable.IsNull() || x.Enable.ValueBool()}
		if x.Type.ValueString() == "group" {
			b["group"] = x.Group.ValueString()
		} else {
			b["action"] = x.Action.ValueString()
		}
		vals := x.fields()
		for _, k := range ruleFields {
			if v := vals[k]; !v.IsNull() && v.ValueString() != "" {
				b[k] = v.ValueString()
			}
		}
		out = append(out, b)
	}
	return map[string]any{"rules": out}
}

func (r *rulesResource) read(ctx context.Context, m *rulesModel, p private, diags *diag.Diagnostics) bool {
	pl, err := m.where().resolve()
	if err != nil {
		diags.AddError("Where", err.Error())
		return true
	}
	resp, err := r.c.Do(ctx, client.Request{Path: pl.base() + "/rules"})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the rules", err)
		return true
	}
	var got struct {
		Rules    []map[string]any `json:"rules"`
		Platform bool             `json:"platform"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the rules", err.Error())
		return true
	}
	items := []attr.Value{}
	for _, x := range got.Rules {
		vals := map[string]attr.Value{}
		for k := range ruleTypes {
			if k == "enable" {
				v, given := x["enable"]
				vals[k] = types.BoolValue(!given || truthy(v))
				continue
			}
			s, _ := x[k].(string)
			vals[k] = strOrNull(s)
		}
		obj, d := types.ObjectValue(ruleTypes, vals)
		diags.Append(d...)
		items = append(items, obj)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: ruleTypes}, items)
	diags.Append(d...)
	m.Rule = list
	if pl.Scope == "cluster" {
		m.Platform = types.BoolValue(got.Platform)
	} else {
		m.Platform = types.BoolNull()
	}
	m.ID = types.StringValue(pl.id())
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

// write puts the list (under the ETag read, if any), then the platform's group first when it is wanted and absent:
// the list's ETag guards the list, and the platform's rule is outside it.
func (r *rulesResource) write(ctx context.Context, m rulesModel, etag string, platform bool, diags *diag.Diagnostics) {
	pl, err := m.where().resolve()
	if err != nil {
		diags.AddError("Where", err.Error())
		return
	}
	body := r.body(ctx, m, diags)
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: pl.base() + "/rules", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot write the rules", err)
		return
	}
	if pl.Scope == "cluster" && m.Platform.ValueBool() && !platform {
		if _, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: pl.base() + "/platform",
			Body: map[string]any{}}); err != nil {
			fail(diags, "Cannot put the platform's group first", err)
		}
	}
}

func (r *rulesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m rulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "firewall.rules.replace") {
		return
	}
	r.write(ctx, m, "", false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *rulesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m rulesModel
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

func (r *rulesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was rulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "firewall.rules.replace") {
		return
	}
	r.write(ctx, m, etagOf(ctx, req.Private), was.Platform.ValueBool(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *rulesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m rulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	pl, err := m.where().resolve()
	if err != nil {
		resp.Diagnostics.AddError("Where", err.Error())
		return
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "PUT", Path: pl.base() + "/rules",
		Body: map[string]any{"rules": []any{}}, IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot empty the rules", err)
	}
}

func (r *rulesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	pl, rest, err := parsePlace(req.ID)
	if err == nil && len(rest) > 0 {
		err = badPlace(req.ID)
	}
	if err != nil {
		resp.Diagnostics.AddError("Bad import id", err.Error())
		return
	}
	resp.Diagnostics.Append(pl.setInto(ctx, resp.State.SetAttribute)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), pl.id())...)
}
