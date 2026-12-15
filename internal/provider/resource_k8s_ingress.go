// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The ingress of the site's Kubernetes cluster (Tulpar 1.34, the capability «k8s»): Traefik's replicas — one setting a
// site — and its routes and middlewares, entries of the seed's `components.devops.ingress` that the ingress's platform
// job applies (the provider waits for it); while the cluster is not deployed, a change waits for its creation (no
// job). The patterns are the seed's, narrowed to what the site keeps as written (a host in lower case, a network as
// its address): a value the site would rewrite could never be read back as planned.

var (
	k8sObjNameRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,40}[a-z0-9])?$`)
	k8sHostRE     = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	k8sPathRE     = regexp.MustCompile(`^/[A-Za-z0-9._~/%-]*$`)
	k8sLabelRE    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	k8sReplicasRE = regexp.MustCompile(`^(auto|[1-9][0-9]?)$`)
	k8sAddressRE  = regexp.MustCompile(`^(lb|l2)$`)
)

const (
	k8sObjNameDesc = "Up to 42 lower-case Latin letters, digits and `-`, a letter or a digit at its ends (not `new`). " +
		"Changing it makes a new object."
	k8sObjNameSays = "must be up to 42 lower-case Latin letters, digits and -, a letter or a digit at its ends"
	k8sLabelSays   = "must be a Kubernetes name: lower-case Latin letters, digits and -"
	k8sPathSays    = "must be a path from /: Latin letters, digits and . _ ~ / % -"
)

// k8sIngressObject: a route or a middleware of the ingress, keyed by its name.
func k8sIngressObject(typeName, kind, title, desc string, fields []bkField, more ...func(*seedResource)) func() resource.Resource {
	return func() resource.Resource {
		r := &seedResource{base: needing("k8s"), typeName: typeName, kind: kind, title: title, desc: desc + k8sNeeds,
			prefix: "/k8s/ingress/", keyRE: k8sObjNameRE, keyDesc: k8sObjNameDesc, keySays: k8sObjNameSays,
			names: "routes have one set of names, middlewares another", fields: fields, waits: true,
			check: notNew}
		for _, f := range more {
			f(r)
		}
		return r
	}
}

// notNew: «new» is a path of the console's forms, not a name.
func notNew(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	if n := cfgString(ctx, cfg, "name", diags); !n.IsUnknown() && n.ValueString() == "new" {
		diags.AddAttributeError(path.Root("name"), "A reserved name", "«new» is taken by the console: choose another.")
	}
}

func init() {
	resources = append(resources,
		func() resource.Resource { return &k8sIngressResource{base: needing("k8s")} },
		k8sIngressObject("_k8s_ingress_route", "routes", "the ingress route",
			"A route of the cluster's ingress (Traefik's IngressRoute): a DNS name and a path prefix sent to a "+
				"Kubernetes service, through middlewares in their order. What the configuration leaves out of its "+
				"optional attributes stays as it acts.",
			[]bkField{
				{name: "host", kind: "string", required: true, re: k8sHostRE,
					reSays: "must be a DNS name in lower case, or *.domain",
					desc:   "The DNS name it answers, in lower case (`*.domain` — every name of the domain)."},
				{name: "path", kind: "string", computed: true, re: k8sPathRE, reSays: k8sPathSays,
					desc: "Its path prefix: `/` — every path."},
				{name: "service", kind: "object", required: true, desc: "The Kubernetes service requests go to.",
					sub: []bkField{
						{name: "namespace", kind: "string", computed: true, re: k8sLabelRE, reSays: k8sLabelSays,
							desc: "Its namespace (`default`)."},
						{name: "name", kind: "string", required: true, re: k8sLabelRE, reSays: k8sLabelSays,
							desc: "Its name."},
						{name: "port", kind: "int", required: true, min: 1, max: 65535, desc: "Its port."},
					}},
				{name: "tls", kind: "bool", computed: true,
					desc: "HTTPS with the site's certificate (`true`); `false` — plain HTTP."},
				{name: "middlewares", kind: "list", computed: true, re: k8sObjNameRE, reSays: k8sObjNameSays,
					unique: true, desc: "Its middlewares, in their order (their names); `[]` — none."},
			}),
		k8sIngressObject("_k8s_ingress_middleware", "middlewares", "the ingress middleware",
			"A middleware of the cluster's ingress: `redirect_https`, `ip_allow` (`sources`), `basic_auth` "+
				"(`users_wo`), `headers` (`sts_seconds`, `frame_deny`), `strip_prefix` (`prefixes`) or `rate_limit` "+
				"(`average`, `burst`). A middleware that routes name is not deleted (destroy the routes first, or "+
				"let Terraform order it: refer to its `name`). Changing its type makes a new one.",
			[]bkField{
				{name: "type", kind: "string", required: true, replace: true,
					enum: []string{"redirect_https", "ip_allow", "basic_auth", "headers", "strip_prefix", "rate_limit"},
					desc: "What it does."},
				{name: "sources", kind: "list", cidr: true, unique: true,
					desc: "`ip_allow`: the networks requests may come from, each as its address (`10.0.0.0/8`)."},
				{name: "sts_seconds", kind: "int", min: 0, max: 1 << 31,
					desc: "`headers`: HSTS's max-age, seconds (`31536000` — a year)."},
				{name: "frame_deny", kind: "bool", trueOnly: true,
					desc: "`headers`: `X-Frame-Options: DENY` (`true` or left out)."},
				{name: "prefixes", kind: "list", re: k8sPathRE, reSays: k8sPathSays,
					desc: "`strip_prefix`: the path prefixes taken away before the service."},
				{name: "average", kind: "int", min: 1, max: 1000000,
					desc: "`rate_limit`: requests a second from one address."},
				{name: "burst", kind: "int", min: 1, max: 1000000, desc: "`rate_limit`: a short burst up to."},
			},
			func(r *seedResource) {
				r.check = checkK8sMiddleware
				r.inline = &bkInline{attr: "users_wo", version: "users_wo_version", field: "users", set: "users_set",
					onlyType: "basic_auth", desc: "`basic_auth`: its users, a line «login:password» each (up to 50); " +
						"the site keeps them hashed (bcrypt) in Tulpar's secrets."}
			}),
	)
}

// k8sMiddlewareFields: the fields each type of middleware takes.
var k8sMiddlewareFields = map[string][]string{"redirect_https": nil, "ip_allow": {"sources"}, "basic_auth": nil,
	"headers": {"sts_seconds", "frame_deny"}, "strip_prefix": {"prefixes"}, "rate_limit": {"average", "burst"}}

func checkK8sMiddleware(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	notNew(ctx, cfg, diags)
	typ := cfgString(ctx, cfg, "type", diags)
	if typ.IsUnknown() || typ.IsNull() {
		return
	}
	own := map[string]bool{}
	for _, f := range k8sMiddlewareFields[typ.ValueString()] {
		own[f] = true
	}
	given := map[string]bool{}
	for _, f := range []bkField{{name: "sources", kind: "list"}, {name: "sts_seconds", kind: "int"},
		{name: "prefixes", kind: "list"}, {name: "average", kind: "int"}, {name: "burst", kind: "int"}} {
		given[f.name] = cfgGiven(ctx, cfg, f, diags)
	}
	var deny types.Bool
	diags.Append(cfg.GetAttribute(ctx, path.Root("frame_deny"), &deny)...)
	given["frame_deny"] = !deny.IsNull()
	for name, is := range given {
		if is && !own[name] {
			diags.AddAttributeError(path.Root(name), "Not for this type",
				fmt.Sprintf("%s is not a field of a middleware of the type «%s»: remove it.", name, typ.ValueString()))
		}
	}
	need := map[string]string{"ip_allow": "sources", "strip_prefix": "prefixes", "rate_limit": "average"}
	if f, ok := need[typ.ValueString()]; ok && !given[f] {
		diags.AddAttributeError(path.Root(f), "Missing", fmt.Sprintf("A middleware of the type «%s» needs %s.",
			typ.ValueString(), f))
	}
	if typ.ValueString() == "headers" && !given["sts_seconds"] && !given["frame_deny"] {
		diags.AddAttributeError(path.Root("sts_seconds"), "Missing",
			"A middleware of the type «headers» needs sts_seconds, frame_deny = true or both.")
	}
}

// cidrList validates each network of a list as the site keeps it: its address, as Go and Python write it.
type cidrList struct{}

func (cidrList) Description(context.Context) string {
	return "each item a network as its address and prefix (10.0.0.0/8)"
}
func (v cidrList) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (cidrList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for i, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() || s.IsNull() {
			continue
		}
		_, n, err := net.ParseCIDR(s.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Bad network",
				fmt.Sprintf("%q is not a network (10.0.0.0/8)", s.ValueString()))
		} else if n.String() != s.ValueString() {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Write the network as its address",
				fmt.Sprintf("%q: the site keeps it as %q — write that.", s.ValueString(), n.String()))
		}
	}
}

// k8sIngressResource is Traefik's replicas of the cluster's ingress and (1.1.0, Tulpar 1.57) the Ingress address — one
// object a site; destroying the resource gives the replicas back to the site («auto») and leaves the address.
type k8sIngressResource struct{ base }

var _ resource.ResourceWithImportState = &k8sIngressResource{}

type k8sIngressModel struct {
	ID           types.String `tfsdk:"id"`
	Replicas     types.String `tfsdk:"replicas"`
	ReplicasAuto types.Int64  `tfsdk:"replicas_auto"`
	Address      types.String `tfsdk:"address"`
}

func (r *k8sIngressResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_ingress"
}

func (r *k8sIngressResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Traefik's replicas of the Kubernetes cluster's ingress and the Ingress address — one " +
			"object a site, applied by the ingress's platform job. Destroying the resource gives the replicas back to " +
			"the site (`auto`) and leaves the address." + k8sNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`ingress`."},
			"replicas": schema.StringAttribute{Required: true,
				MarkdownDescription: "`auto` (one a worker, up to the site's choice) or a number from 1 up to the " +
					"cluster's workers (two replicas never share a worker).",
				Validators: []validator.String{stringvalidator.RegexMatches(k8sReplicasRE,
					"must be auto or a number from 1")}},
			"replicas_auto": schema.Int64Attribute{Computed: true,
				MarkdownDescription: "How many replicas `auto` gives now."},
			"address": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Who holds the Ingress address (Tulpar 1.57.0+): `lb` — the balancer pair (a " +
					"Traefik update without refusals; the pair is deployed by the same job if it never was), `l2` — " +
					"Cilium over L2, no balancer. The address itself stays (DNS records too); to the pair without a " +
					"break, back to L2 with a break of a few seconds. Left out — stays as it acts.",
				Validators: []validator.String{stringvalidator.RegexMatches(k8sAddressRE, "must be lb or l2")}},
		},
	}
}

func (r *k8sIngressResource) read(ctx context.Context, m *k8sIngressModel, p private, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/k8s/ingress"})
	if err != nil {
		fail(diags, "Cannot read the ingress", err)
		return
	}
	var got struct {
		Replicas     any     `json:"replicas"`
		ReplicasAuto any     `json:"replicas_auto"`
		Address      *string `json:"address"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the ingress", err.Error())
		return
	}
	m.ID, m.Replicas, m.ReplicasAuto = types.StringValue("ingress"), types.StringValue(asString(got.Replicas)),
		asInt64(got.ReplicasAuto)
	m.Address = types.StringNull() // a site before 1.57 has none
	if got.Address != nil {
		m.Address = types.StringValue(*got.Address)
	}
	keepETag(ctx, p, resp.ETag, diags)
}

// put sends the replicas (a number as a number) and the address when it is known, and waits for the ingress's job.
func (r *k8sIngressResource) put(ctx context.Context, replicas string, address types.String, etag string,
	diags *diag.Diagnostics) {
	var v any = replicas
	if n, err := strconv.Atoi(replicas); err == nil {
		v = n
	}
	body := map[string]any{"replicas": v}
	if known(address) {
		body["address"] = address.ValueString()
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/k8s/ingress", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot set the ingress's replicas and address", err)
	}
}

func (r *k8sIngressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m k8sIngressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	r.read(ctx, &probe, resp.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, m.Replicas.ValueString(), m.Address, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sIngressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m k8sIngressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sIngressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m k8sIngressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m.Replicas.ValueString(), m.Address, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete gives the replicas back to the site («auto»); the address stays.
func (r *k8sIngressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, "auto", types.StringNull(), etagOf(ctx, req.Private), &resp.Diagnostics)
}

func (r *k8sIngressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "ingress" {
		resp.Diagnostics.AddError("Bad import id", "the ingress's replicas are imported as «ingress»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "ingress")...)
}
