// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// Server provisioning (Tulpar 1.36, the capability «provision»): the BMCs of the site's servers and the servers that
// announced themselves over the network (PXE) or were read from their BMC, approved into the seed as nodes — the
// installer answers them, they install and join their cluster.

var (
	bmcAddressRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)
	bmcUserRE        = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	bmcFingerprintRE = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
	provisionNodeRE  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	provisionMACRE   = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
)

const provisionNeeds = " Needs Tulpar 1.36.0+ and the licence's function «provision»."

func init() {
	resources = append(resources,
		func() resource.Resource {
			return &seedResource{base: needing("provision"), typeName: "_bmc", kind: "bmcs", title: "the BMC",
				desc: "A server's BMC (Redfish) the site reads servers from, installs them through (the installer " +
					"on its virtual CD) and powers them with: its account, its password written only, its TLS. A " +
					"BMC whose certificate no trusted CA signed is refused with the fingerprint it presents — compare " +
					"it with the BMC's certificate page and pin it (`tls_fingerprint`). Kept in the seed " +
					"(`components.provision.bmc`), the password in the site's secrets; read with its ETag and " +
					"changed whole under `If-Match`." + provisionNeeds,
				prefix: "/provision/", key: "address", keyRE: bmcAddressRE,
				keySays: "must be a name or an IPv4/IPv6 address (and a port after «:»)",
				keyDesc: "The BMC's address: a name or an IP address, a port after `:`. Changing it makes a new BMC.",
				names:   "a BMC's address is its own",
				check:   bmcCheck,
				fields: []bkField{
					{name: "user", kind: "string", required: true, re: bmcUserRE,
						reSays: "must be up to 64 Latin letters, digits and . _ @ -",
						desc:   "The BMC's account (Redfish)."},
					{name: "tls_fingerprint", kind: "string", re: bmcFingerprintRE,
						reSays: "must be the SHA-256 fingerprint: 32 bytes in upper-case hex, colon-separated (AB:CD:…)",
						desc: "The SHA-256 fingerprint of the BMC's certificate, pinned (32 bytes in upper-case hex, " +
							"colon-separated) — for a certificate no trusted CA signed."},
					{name: "insecure", kind: "bool", dflt: false,
						desc: "Do not check the BMC's certificate at all — only where it cannot be pinned (not with " +
							"`tls_fingerprint`)."},
					{name: "node", kind: "string", re: provisionNodeRE, reSays: "must be a node's name",
						desc: "The node whose server this BMC is, as the page «Servers» shows it."},
				},
				inline: &bkInline{attr: "password_wo", version: "password_wo_version", field: "password",
					set: "password_set", required: true,
					setDesc: "Whether the site keeps the BMC's password (it is never read back).",
					desc:    "The BMC account's password (1–256 printable characters), kept in the site's secrets."},
			}
		},
		func() resource.Resource { return &provisionServerResource{base: needing("provision")} },
	)
}

// bmcCheck: a pinned certificate is checked — `insecure` is for one that cannot be pinned.
func bmcCheck(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var fp types.String
	var insecure types.Bool
	diags.Append(cfg.GetAttribute(ctx, path.Root("tls_fingerprint"), &fp)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("insecure"), &insecure)...)
	if known(fp) && known(insecure) && insecure.ValueBool() {
		diags.AddAttributeError(path.Root("insecure"), "A pinned certificate is checked",
			"With tls_fingerprint the BMC's certificate is checked against it: remove insecure.")
	}
}

// --- tulpar_provision_server -----------------------------------------------------------------------------------------

// provisionServerResource is a server approved into the seed as a node: found by its serial number or its MAC among
// the servers that announced themselves; made — approved (the installer answers it, it installs and joins its
// cluster); destroyed — rejected while it is not installed (its approval undone: the node leaves the seed), otherwise
// left as the node it is, with a warning.
type provisionServerResource struct{ base }

var _ resource.ResourceWithImportState = &provisionServerResource{}

type provisionServerModel struct {
	ID       types.String `tfsdk:"id"`
	Serial   types.String `tfsdk:"serial"`
	MAC      types.String `tfsdk:"mac"`
	Node     types.String `tfsdk:"node"`
	IP       types.String `tfsdk:"ip"`
	Cluster  types.String `tfsdk:"cluster"`
	Site     types.String `tfsdk:"site"`
	ServerID types.String `tfsdk:"server_id"`
	State    types.String `tfsdk:"state"`
}

// the states in which a server is not installed: a destroy rejects it
var provisionNotInstalled = map[string]bool{"discovered": true, "approved": true, "rejected": true}

// the states in which a server is not approved: not the server the configuration approves — gone
var provisionNotApproved = map[string]bool{"discovered": true, "rejected": true}

func (r *provisionServerResource) Metadata(_ context.Context, req resource.MetadataRequest,
	resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_provision_server"
}

func (r *provisionServerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	// left out, the server's own (its state first: an unknown would make it anew)
	keepOrReplace := []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
		stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A server approved into the seed as a node of the site: found by its serial number or " +
			"its MAC among the servers that announced themselves (booted over the network from the provisioning " +
			"network, or read from their BMC). Made — approved with the console's checks (a taken name or address, " +
			"an unknown cluster are refused in its words): the installer answers it, it installs, a person " +
			"confirms its SSH key from its own screen and it joins its cluster. Nothing is changed in place: any " +
			"change makes it anew. Destroyed — rejected while it is not installed (its approval undone: the node " +
			"leaves the seed); an installed server stays the node it is, and a warning says so." + provisionNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep,
				MarkdownDescription: "The server's id (as `server_id`)."},
			"serial": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 128),
					stringvalidator.ExactlyOneOf(path.MatchRoot("serial"), path.MatchRoot("mac"))},
				MarkdownDescription: "The server's serial number, as it reports it (or `mac`)."},
			"mac": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(provisionMACRE,
					"must be a MAC address in lower case: aa:bb:cc:dd:ee:ff")},
				MarkdownDescription: "One of the server's MAC addresses, in lower case (or `serial`)."},
			"node": schema.StringAttribute{Required: true, PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(provisionNodeRE,
					"must be lower-case Latin letters, digits and -, a letter first")},
				MarkdownDescription: "The node's name in the seed."},
			"ip": schema.StringAttribute{Required: true, PlanModifiers: replace,
				Validators:          []validator.String{ipv4Validator{}},
				MarkdownDescription: "The node's address in the management network (IPv4)."},
			"cluster": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepOrReplace,
				Validators: []validator.String{stringvalidator.RegexMatches(vdiClusterRE,
					"must be a cluster's name")},
				MarkdownDescription: "The cluster it joins (the site's only cluster — leave it out). Left out, the " +
					"cluster a server approved already is in is read, and nothing is made anew."},
			"site": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepOrReplace,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 64)},
				MarkdownDescription: "The site (data centre) of the node, when the site has several. Left out, the " +
					"site a server approved already is in is read."},
			"server_id": schema.StringAttribute{Computed: true, PlanModifiers: keep,
				MarkdownDescription: "The server's id among the discovered ones."},
			"state": schema.StringAttribute{Computed: true, PlanModifiers: keep,
				MarkdownDescription: "Where the server is: `approved`, `installing`, `installed`, `joining`, " +
					"`burnin`, `ready`, `failed`, `rejected`."},
		},
	}
}

// ipv4Validator: an IPv4 address.
type ipv4Validator struct{}

func (ipv4Validator) Description(context.Context) string         { return "an IPv4 address" }
func (ipv4Validator) MarkdownDescription(context.Context) string { return "an IPv4 address" }
func (ipv4Validator) ValidateString(_ context.Context, req validator.StringRequest,
	resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	if ip := net.ParseIP(req.ConfigValue.ValueString()); ip == nil || ip.To4() == nil ||
		strings.Contains(req.ConfigValue.ValueString(), ":") {
		resp.Diagnostics.AddAttributeError(req.Path, "Not an IPv4 address",
			"The node's address must be an IPv4 address of the management network.")
	}
}

// provisionServer is a server as the API answers it.
type provisionServer struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Serial  *string  `json:"serial"`
	MACs    []string `json:"macs"`
	Node    *string  `json:"node"`
	IP      *string  `json:"ip"`
	Cluster *string  `json:"cluster"`
	Site    *string  `json:"site"`
}

// find: the server the configuration names (its serial number or one of its MACs); nil — none announced itself.
func (r *provisionServerResource) find(ctx context.Context, m provisionServerModel,
	diags *diag.Diagnostics) *provisionServer {
	resp, err := r.c.Do(ctx, client.Request{Path: "/provision/servers"})
	if err != nil {
		fail(diags, "Cannot read the servers", err)
		return nil
	}
	var got struct {
		Items []provisionServer `json:"items"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the servers", err.Error())
		return nil
	}
	var hits []provisionServer
	for _, s := range got.Items {
		if known(m.Serial) && s.Serial != nil && *s.Serial == m.Serial.ValueString() {
			hits = append(hits, s)
		}
		if known(m.MAC) {
			for _, mac := range s.MACs {
				if strings.EqualFold(mac, m.MAC.ValueString()) {
					hits = append(hits, s)
					break
				}
			}
		}
	}
	// a server rejected before and announced again is one record; of several, the one not rejected
	for _, s := range hits {
		if s.State != "rejected" {
			return &s
		}
	}
	if len(hits) > 0 {
		return &hits[0]
	}
	return nil
}

func (m provisionServerModel) names() string {
	if known(m.Serial) {
		return "the serial number «" + m.Serial.ValueString() + "»"
	}
	return "the MAC «" + m.MAC.ValueString() + "»"
}

func strOf(v types.String) string { return v.ValueString() }

func sameOr(p *string, v types.String) bool {
	if !known(v) {
		return true
	}
	return p != nil && *p == v.ValueString()
}

func (r *provisionServerResource) Create(ctx context.Context, req resource.CreateRequest,
	resp *resource.CreateResponse) {
	var m provisionServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	srv := r.find(ctx, m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if srv == nil {
		resp.Diagnostics.AddError("The server has not announced itself",
			fmt.Sprintf("No server with %s is among the site's servers: boot it over the network (PXE) from the "+
				"provisioning network, or read it from its BMC (the console's «Серверы», or "+
				"POST /api/v1/provision/bmcs/{address}/read), then apply again.", m.names()))
		return
	}
	switch srv.State {
	case "discovered", "failed", "rejected":
		body := map[string]any{"node": strOf(m.Node), "ip": strOf(m.IP)}
		if known(m.Cluster) {
			body["cluster"] = strOf(m.Cluster)
		}
		if known(m.Site) {
			body["site"] = strOf(m.Site)
		}
		if _, _, err := r.c.Change(ctx, client.Request{Method: "POST",
			Path: "/provision/servers/" + client.PathEscape(srv.ID) + "/approve", Body: body}); err != nil {
			fail(&resp.Diagnostics, "Cannot approve the server", err)
			return
		}
	default: // approved or further already: as the configuration says — taken as it is; otherwise said
		if !sameOr(srv.Node, m.Node) || !sameOr(srv.IP, m.IP) || !sameOr(srv.Cluster, m.Cluster) ||
			!sameOr(srv.Site, m.Site) {
			resp.Diagnostics.AddError("The server is approved otherwise",
				fmt.Sprintf("The server with %s is %s as the node %s (%s): import it as it is, or reject it in "+
					"the console first.", m.names(), srv.State, deref(srv.Node), deref(srv.IP)))
			return
		}
	}
	m.ServerID, m.ID = types.StringValue(srv.ID), types.StringValue(srv.ID)
	if gone := r.read(ctx, &m, &resp.Diagnostics); gone && !resp.Diagnostics.HasError() {
		resp.Diagnostics.AddError("The server is gone", "The site no longer lists the server it just approved.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func deref(p *string) string {
	if p == nil {
		return "—"
	}
	return *p
}

// read fills the model from the API: the server of `server_id` (found by the serial number or the MAC when an import
// left it unknown); true — the site no longer has it approved (a person rejected it in the console, even with the
// node a person planned still in the seed: the next plan approves it again). The serial number and the MAC stay as
// the configuration names them.
func (r *provisionServerResource) read(ctx context.Context, m *provisionServerModel, diags *diag.Diagnostics) bool {
	id := m.ServerID.ValueString()
	if !known(m.ServerID) || id == "" {
		srv := r.find(ctx, *m, diags)
		if diags.HasError() || srv == nil {
			return true
		}
		id = srv.ID
	}
	resp, err := r.c.Do(ctx, client.Request{Path: "/provision/servers/" + client.PathEscape(id)})
	if client.IsNotFound(err) {
		return true
	}
	if err != nil {
		fail(diags, "Cannot read the server", err)
		return false
	}
	var got provisionServer
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the server", err.Error())
		return false
	}
	if provisionNotApproved[got.State] {
		return true
	}
	m.ID, m.ServerID, m.State = types.StringValue(got.ID), types.StringValue(got.ID), types.StringValue(got.State)
	m.Node, m.IP = types.StringPointerValue(got.Node), types.StringPointerValue(got.IP)
	m.Cluster, m.Site = types.StringPointerValue(got.Cluster), types.StringPointerValue(got.Site)
	return false
}

func (r *provisionServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m provisionServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if gone := r.read(ctx, &m, &resp.Diagnostics); gone {
		if !resp.Diagnostics.HasError() {
			resp.State.RemoveResource(ctx)
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update: every attribute replaces the resource — nothing changes in place.
func (r *provisionServerResource) Update(ctx context.Context, req resource.UpdateRequest,
	resp *resource.UpdateResponse) {
	var m provisionServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete rejects a server not installed (its approval undone: the node leaves the seed); an installed one stays the
// node it is — a warning says so.
func (r *provisionServerResource) Delete(ctx context.Context, req resource.DeleteRequest,
	resp *resource.DeleteResponse) {
	var m provisionServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if gone := r.read(ctx, &m, &resp.Diagnostics); gone || resp.Diagnostics.HasError() {
		return
	}
	if !provisionNotInstalled[m.State.ValueString()] {
		resp.Diagnostics.AddWarning("The server stays a node of the site",
			fmt.Sprintf("The server %s is %s as the node %s: destroying the resource does not uninstall it — it "+
				"stays in the seed and in its cluster. To retire it, take the node out of its cluster in the console.",
				m.ServerID.ValueString(), m.State.ValueString(), m.Node.ValueString()))
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "POST",
		Path: "/provision/servers/" + client.PathEscape(m.ServerID.ValueString()) + "/reject",
		Body: map[string]any{}}); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot reject the server", err)
	}
}

// ImportState: `serial/<serial number>` or `mac/<MAC>` — the attribute the configuration names the server by.
func (r *provisionServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	kind, value, ok := strings.Cut(req.ID, "/")
	if !ok || value == "" || (kind != "serial" && kind != "mac") {
		resp.Diagnostics.AddError("Bad import id",
			"A server is imported as serial/<its serial number> or mac/<one of its MACs, in lower case>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(kind), value)...)
}
