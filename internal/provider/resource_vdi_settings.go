// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// vdiSettingsResource is the site's VDI settings — one per site, `GET`/`PUT /vdi/settings`: the portal, the SPICE and
// RDP gateways, the sessions' policies, the thin clients. The site reads them as they act (its defaults filled), and a
// `PUT` replaces them whole, so a change sends every value: what the configuration leaves out is the site's, kept
// once read. Destroying the resource leaves them as they are (VDI is not switched off by it).
type vdiSettingsResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &vdiSettingsResource{}
	_ resource.ResourceWithValidateConfig = &vdiSettingsResource{}
)

const vdiSettingsPath = "/vdi/settings"

// vdiDefaultTitles: the portal's default title in English and Kazakh — the site keeps it as «Рабочие места», the
// default said in each visitor's language.
var vdiDefaultTitles = []string{"Desktops", "Жұмыс орындары"}

func init() {
	resources = append(resources, func() resource.Resource { return &vdiSettingsResource{base: needing("vdi")} })
}

func vdiSettingsFields() []bkField {
	c := func(name, kind, desc string, lo, hi int64) bkField {
		return bkField{name: name, kind: kind, computed: true, min: lo, max: hi, desc: desc}
	}
	host := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	return []bkField{
		{name: "enabled", kind: "bool", computed: true, desc: "VDI is on: the portal, the pools, the clients."},
		{name: "portal", kind: "object", computed: true, desc: "The users' portal.", sub: []bkField{
			{name: "title", kind: "string", computed: true, re: vdiTitleRE,
				reSays: "must be up to 80 characters: no < >, no spaces at its ends",
				desc:   "Its title; the default «Рабочие места» is said in each visitor's language."},
			{name: "providers", kind: "list", computed: true, re: regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`),
				reSays: "must be a directory's id or local", unique: true, minItems: 1,
				desc: "Where users sign in from: directories' ids and `local` (EVI's own accounts)."},
			c("session_hours", "int", "A portal session's hours.", 1, 24),
			c("html5", "bool", "Desktops in the browser.", 0, 0),
			c("lockout_fails", "int", "Failed sign-ins that lock an account for `lockout_min` (0 — never).", 0, 100),
			c("lockout_min", "int", "Minutes of a lockout.", 1, 1440),
		}},
		{name: "gateway", kind: "object", computed: true, desc: "The SPICE gateway for clients outside.", sub: []bkField{
			c("enabled", "bool", "It is on (it needs `address`).", 0, 0),
			{name: "address", kind: "string", computed: true, re: host, reSays: "must be a host name or an IPv4 address",
				desc: "The name or address clients reach it by."},
			c("port", "int", "Its port.", 1024, 65535),
		}},
		{name: "rdp_gateway", kind: "object", computed: true, desc: "The console's RDP gateway to physical stations.",
			sub: []bkField{
				c("enabled", "bool", "It is on (it needs `address`).", 0, 0),
				{name: "address", kind: "string", computed: true, re: host,
					reSays: "must be a host name or an IPv4 address",
					desc:   "The name or address RDP clients reach the console by."},
				c("port", "int", "Its port.", 1, 65535),
				c("probe_min", "int", "How often the stations are probed, minutes (0 — when given out).", 0, 1440),
			}},
		{name: "policies", kind: "object", computed: true, desc: "The sessions' policies.", sub: []bkField{
			c("reserve_min", "int", "Minutes a given desktop waits for its user.", 1, 120),
			c("logoff_grace_s", "int", "Seconds a desktop stays taken after its user signs out.", 10, 3600),
			c("logoff_after_disconnect_min", "int", "Without the guest agent: minutes before a disconnected "+
				"session counts as ended.", 1, 10080),
			c("interval_s", "int", "The VDI service's pass, seconds.", 5, 600),
			c("concurrency", "int", "Clones and refreshes at a time per cluster.", 1, 32),
		}},
		{name: "clients", kind: "object", computed: true, desc: "VDI clients and thin clients.", sub: []bkField{
			c("enabled", "bool", "The clients' API.", 0, 0),
			c("require_device", "bool", "Clients sign in only from enrolled devices.", 0, 0),
			c("browser", "bool", "Users sign in to the portal from a browser too.", 0, 0),
			c("enrollment_ttl_h", "int", "Hours an enrollment code lives.", 1, 720),
			c("heartbeat_s", "int", "Seconds between a client's calls.", 10, 600),
			{name: "default_policy", kind: "string", computed: true, re: vdiNameRE, reSays: "must be a policy's name",
				desc: "The client policy of a device without its own (`tulpar_vdi_client_policy`'s `name`)."},
		}},
	}
}

func (r *vdiSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vdi_settings"
}

func (r *vdiSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`settings`."},
	}
	for _, f := range vdiSettingsFields() {
		attrs[f.name] = f.attribute()
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "The site's VDI settings (one per site): " +
		"the portal, the SPICE and RDP gateways, the sessions' policies, the thin clients. What the configuration " +
		"leaves out is the site's, kept once read. Destroying the resource leaves the settings as they are (VDI is " +
		"not switched off by it). Each change carries the ETag read." + vdiNeeds}
}

// ValidateConfig: the portal's default title is written as the site keeps it.
func (r *vdiSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var title types.String
	p := path.Root("portal").AtName("title")
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, p, &title)...)
	for _, t := range vdiDefaultTitles {
		if title.ValueString() == t {
			resp.Diagnostics.AddAttributeError(p, "Write the default title as «Рабочие места»",
				fmt.Sprintf("«%s» is the default title in another language: the site keeps it as «Рабочие места» and "+
					"each visitor reads it in their language.", t))
		}
	}
}

// body: the settings of the plan as the API takes them (what is not known yet — not sent: the site's).
func (r *vdiSettingsResource) body(ctx context.Context, g getter, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for _, f := range vdiSettingsFields() {
		if v := fieldValue(ctx, g, path.Root(f.name), f, diags); v != nil {
			out[f.name] = v
		}
	}
	return out
}

// get reads the settings as they act and their ETag.
func (r *vdiSettingsResource) get(ctx context.Context, diags *diag.Diagnostics) (map[string]any, string) {
	resp, err := r.c.Do(ctx, client.Request{Path: vdiSettingsPath})
	if err != nil {
		fail(diags, "Cannot read the VDI settings", err)
		return nil, ""
	}
	got := map[string]any{}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the VDI settings", err.Error())
		return nil, ""
	}
	return got, resp.ETag
}

func (r *vdiSettingsResource) set(ctx context.Context, got map[string]any, etag string, st setter, p private,
	diags *diag.Diagnostics) {
	diags.Append(st.SetAttribute(ctx, path.Root("id"), "settings")...)
	for _, f := range vdiSettingsFields() {
		diags.Append(st.SetAttribute(ctx, path.Root(f.name), attrValue(ctx, f, got[f.name], diags))...)
	}
	keepETag(ctx, p, etag, diags)
}

// put writes the settings; false — not written.
func (r *vdiSettingsResource) put(ctx context.Context, body map[string]any, ifMatch string,
	diags *diag.Diagnostics) bool {
	_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: vdiSettingsPath, Body: body, IfMatch: ifMatch})
	if err != nil {
		fail(diags, "Cannot change the VDI settings", err)
		return false
	}
	return true
}

// readInto fills the state from the settings as the site has them now.
func (r *vdiSettingsResource) readInto(ctx context.Context, st setter, p private, diags *diag.Diagnostics) {
	if got, etag := r.get(ctx, diags); got != nil {
		r.set(ctx, got, etag, st, p, diags)
	}
}

// Create: the site's settings, read now, with the configuration's values over them (under the ETag read).
func (r *vdiSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	got, etag := r.get(ctx, &resp.Diagnostics)
	plan := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	for k, v := range plan {
		sub, ok := v.(map[string]any)
		was, _ := got[k].(map[string]any)
		if !ok || was == nil {
			got[k] = v
			continue
		}
		for kk, vv := range sub {
			was[kk] = vv
		}
	}
	// the state stays null until the settings are written: a refused change records nothing
	if r.put(ctx, got, etag, &resp.Diagnostics) {
		resp.State.Raw = req.Plan.Raw.Copy()
		r.readInto(ctx, &resp.State, resp.Private, &resp.Diagnostics)
	}
}

func (r *vdiSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.ready(ctx, &resp.Diagnostics) {
		r.readInto(ctx, &resp.State, resp.Private, &resp.Diagnostics)
	}
}

func (r *vdiSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	body := r.body(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	// not written: the state stays the prior one (the framework's) — the next apply makes the change again
	if r.put(ctx, body, etagOf(ctx, req.Private), &resp.Diagnostics) {
		resp.State.Raw = req.Plan.Raw.Copy()
		r.readInto(ctx, &resp.State, resp.Private, &resp.Diagnostics)
	}
}

func (r *vdiSettingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *vdiSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	if req.ID != "settings" {
		resp.Diagnostics.AddError("Bad import id", "The VDI settings are imported as «settings».")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "settings")...)
}
