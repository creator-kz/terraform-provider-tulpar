// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &fwOptionsResource{base: needing("objects.etag")} })
}

// fwOptionsResource is a firewall's options of a cluster, a node or a guest: only those given are managed.
type fwOptionsResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &fwOptionsResource{}
	_ resource.ResourceWithValidateConfig = &fwOptionsResource{}
)

type fwOptionsModel struct {
	ID          types.String `tfsdk:"id"`
	Scope       types.String `tfsdk:"scope"`
	Cluster     types.String `tfsdk:"cluster"`
	Node        types.String `tfsdk:"node"`
	VMID        types.Int64  `tfsdk:"vmid"`
	Enable      types.Bool   `tfsdk:"enable"`
	PolicyIn    types.String `tfsdk:"policy_in"`
	PolicyOut   types.String `tfsdk:"policy_out"`
	NoSmurfs    types.Bool   `tfsdk:"nosmurfs"`
	TCPFlags    types.Bool   `tfsdk:"tcpflags"`
	LogLevelIn  types.String `tfsdk:"log_level_in"`
	LogLevelOut types.String `tfsdk:"log_level_out"`
	IPFilter    types.Bool   `tfsdk:"ipfilter"`
	MACFilter   types.Bool   `tfsdk:"macfilter"`
	DHCP        types.Bool   `tfsdk:"dhcp"`
	NDP         types.Bool   `tfsdk:"ndp"`
	RAdv        types.Bool   `tfsdk:"radv"`
}

func (m *fwOptionsModel) where() placeIn {
	return placeIn{Scope: m.Scope, Cluster: m.Cluster, Node: m.Node, VMID: m.VMID}
}

// options are the model's options by the API's names.
func (m *fwOptionsModel) options() map[string]any {
	return map[string]any{"enable": &m.Enable, "policy_in": &m.PolicyIn, "policy_out": &m.PolicyOut,
		"nosmurfs": &m.NoSmurfs, "tcpflags": &m.TCPFlags, "log_level_in": &m.LogLevelIn,
		"log_level_out": &m.LogLevelOut, "ipfilter": &m.IPFilter, "macfilter": &m.MACFilter, "dhcp": &m.DHCP,
		"ndp": &m.NDP, "radv": &m.RAdv}
}

// optionsOf is which options each scope has.
var optionsOf = map[string][]string{
	"cluster":   {"enable", "policy_in", "policy_out"},
	"node":      {"enable", "nosmurfs", "tcpflags", "log_level_in", "log_level_out"},
	"vm":        {"enable", "ipfilter", "macfilter", "dhcp", "ndp", "radv", "policy_in", "policy_out"},
	"container": {"enable", "ipfilter", "macfilter", "dhcp", "ndp", "radv", "policy_in", "policy_out"},
}

// EVI leaves its defaults out of what it shows
var optionDefaults = map[string]string{"policy_in": "DROP", "policy_out": "ACCEPT", "log_level_in": "nolog",
	"log_level_out": "nolog"}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (r *fwOptionsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_options"
}

func (r *fwOptionsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := placeAttrs([]string{"cluster", "node", "vm", "container"},
		"Whose firewall: `cluster`, `node`, `vm` or `container`.")
	attrs["id"] = schema.StringAttribute{Computed: true, PlanModifiers: keepID,
		MarkdownDescription: "`cluster/c1`, `node/evi01`, `vm/c1/101`, `container/c1/200`."}
	b := func(desc string) schema.Attribute {
		return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
	}
	s := func(desc string, valid ...string) schema.Attribute {
		return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
			PlanModifiers: keepID, Validators: []validator.String{stringvalidator.OneOf(valid...)}}
	}
	attrs["enable"] = b("The firewall is on.")
	attrs["policy_in"] = s("Inbound policy (a cluster's, a guest's). The provider confirms closing itself — the "+
		"configuration is the confirmation: it types a cluster's name and passes a guest's «closed». A cluster's "+
		"policy other than `ACCEPT` needs the platform's group first: `platform = true` on its "+
		"`tulpar_firewall_rules`, with these options depending on it.", "ACCEPT", "DROP", "REJECT")
	attrs["policy_out"] = s("Outbound policy (a cluster's, a guest's).", "ACCEPT", "DROP", "REJECT")
	attrs["nosmurfs"] = b("A node's: the smurf filter.")
	attrs["tcpflags"] = b("A node's: the filter of bad TCP flags.")
	levels := []string{"nolog", "emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
	attrs["log_level_in"] = s("A node's: the log level of inbound packets.", levels...)
	attrs["log_level_out"] = s("A node's: the log level of outbound packets.", levels...)
	attrs["ipfilter"] = b("A guest's: only its own addresses (the IP sets `ipfilter-netN`).")
	attrs["macfilter"] = b("A guest's: only its own MAC.")
	attrs["dhcp"] = b("A guest's: DHCP allowed.")
	attrs["ndp"] = b("A guest's: NDP allowed.")
	attrs["radv"] = b("A guest's: router advertisements allowed.")
	resp.Schema = schema.Schema{
		MarkdownDescription: "The firewall's options of a cluster, a node or a guest. Only the options given are " +
			"managed (one left out keeps its value); destroying the resource leaves them as they are.",
		Attributes: attrs}
}

func (r *fwOptionsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m fwOptionsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.where().check(&resp.Diagnostics)
	if m.Scope.IsNull() || m.Scope.IsUnknown() {
		return
	}
	scope := m.Scope.ValueString()
	for k, ptr := range m.options() {
		if v := ptr.(attr.Value); !v.IsNull() && !has(optionsOf[scope], k) {
			resp.Diagnostics.AddAttributeError(path.Root(k), "Not an option of this scope",
				fmt.Sprintf("Scope %s has %v.", scope, optionsOf[scope]))
		}
	}
}

func (r *fwOptionsResource) read(ctx context.Context, m *fwOptionsModel, p private, diags *diag.Diagnostics) bool {
	pl, err := m.where().resolve()
	if err != nil {
		diags.AddError("Where", err.Error())
		return true
	}
	resp, err := r.c.Do(ctx, client.Request{Path: pl.base()})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the firewall", err)
		return true
	}
	var got struct {
		Options     map[string]any `json:"options"`
		OptionsETag string         `json:"options_etag"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the firewall", err.Error())
		return true
	}
	mine := optionsOf[pl.Scope]
	for k, ptr := range m.options() {
		v := got.Options[k]
		switch f := ptr.(type) {
		case *types.Bool:
			*f = types.BoolNull()
			if has(mine, k) {
				*f = types.BoolValue(truthy(v))
			}
		case *types.String:
			*f = types.StringNull()
			if has(mine, k) {
				s, _ := v.(string)
				if s == "" {
					s = optionDefaults[k]
				}
				*f = types.StringValue(s)
			}
		}
	}
	m.ID = types.StringValue(pl.id())
	keepETag(ctx, p, got.OptionsETag, diags)
	return true
}

func (r *fwOptionsResource) write(ctx context.Context, m fwOptionsModel, etag string, diags *diag.Diagnostics) {
	pl, err := m.where().resolve()
	if err != nil {
		diags.AddError("Where", err.Error())
		return
	}
	body := map[string]any{}
	for k, ptr := range m.options() {
		v := ptr.(attr.Value)
		if v.IsNull() || v.IsUnknown() {
			continue
		}
		if !has(optionsOf[pl.Scope], k) {
			diags.AddAttributeError(path.Root(k), "Not an option of this scope",
				fmt.Sprintf("Scope %s has %v.", pl.Scope, optionsOf[pl.Scope]))
			continue
		}
		switch f := ptr.(type) {
		case *types.Bool:
			body[k] = f.ValueBool()
		case *types.String:
			body[k] = f.ValueString()
		}
	}
	if diags.HasError() || len(body) == 0 {
		return
	}
	switch pl.Scope {
	case "cluster":
		body["confirm"] = pl.Cluster // closing a cluster is confirmed by its name: the configuration is the confirmation
	case "vm", "container":
		body["closed_ok"] = true
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "PUT", Path: pl.base() + "/options", Body: body, IfMatch: etag})
	if err == nil {
		return
	}
	if pl.Scope == "cluster" && client.StatusOf(err) == http.StatusConflict {
		diags.AddError("Cannot set the cluster's firewall options", "Closing a cluster needs the platform's group "+
			"first: set platform = true on the cluster's tulpar_firewall_rules and make these options depend on it "+
			"(depends_on).\n\n"+err.Error())
		return
	}
	fail(diags, "Cannot set the firewall's options", err)
}

func (r *fwOptionsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m fwOptionsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.write(ctx, m, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.AddError("The firewall is gone", "The object whose firewall this is was not found.")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *fwOptionsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m fwOptionsModel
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

func (r *fwOptionsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m fwOptionsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.write(ctx, m, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete leaves the options as they are: the firewall is the object's.
func (r *fwOptionsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *fwOptionsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	pl, rest, err := parsePlace(req.ID)
	if err != nil || len(rest) > 0 || pl.Scope == "group" {
		resp.Diagnostics.AddError("Bad import id", "cluster/<cluster>, node/<node>, vm/<cluster>/<vmid> or "+
			"container/<cluster>/<vmid> is expected")
		return
	}
	resp.Diagnostics.Append(pl.setInto(ctx, resp.State.SetAttribute)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), pl.id())...)
}
