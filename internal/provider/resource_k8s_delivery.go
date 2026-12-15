// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// Delivery through Argo CD (Tulpar 1.59, the capability «k8s»): Argo CD delivers the teams' applications from GitLab's
// repositories by delivery projects. Its settings — on or off and the AD groups of its administrators — are one object
// a site (`components.devops.argocd` of the seed); a delivery project is an object of its own, keyed by its name: the
// repositories it takes from, the namespaces it delivers to, how and when. Both are applied by the Argo CD part of the
// DevOps job (the provider waits for it). The patterns are the site's, narrowed to what it keeps as written: a value
// the site would rewrite (a repository with «.git», a group with a space at its end) could never be read back as
// planned.

const k8sDeliveryNeeds = " Needs Tulpar 1.59.0+ and the licence's function «k8s»."

var (
	// deliveryGroupRE: an AD group as the site keeps it (tulpar.config.argocd.GROUP_RE, no space at its ends)
	deliveryGroupRE = regexp.MustCompile(`^[A-Za-zА-Яа-яЁё0-9]([A-Za-zА-Яа-яЁё0-9 ._-]{0,62}[A-Za-zА-Яа-яЁё0-9._-])?$`)
	deliveryNameRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	deliveryRepoRE  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)+$`)
	deliveryNSRE    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	deliveryCronRE  = func() *regexp.Regexp {
		f := `(\*|[0-9]{1,2}(-[0-9]{1,2})?)(/[0-9]{1,2})?(,(\*|[0-9]{1,2}(-[0-9]{1,2})?)(/[0-9]{1,2})?)*`
		return regexp.MustCompile(`^` + f + `( ` + f + `){4}$`)
	}()
	deliveryDurationRE = regexp.MustCompile(`^[1-9][0-9]{0,3}[mh]$`)
	// deliveryReserved: the platform's namespaces, never a team's (tulpar.config.argocd.RESERVED_NAMESPACES)
	deliveryReserved = map[string]bool{"default": true, "kube-system": true, "kube-public": true,
		"kube-node-lease": true, "argocd": true, "gitlab": true, "harbor": true, "buildkit": true, "cert-manager": true,
		"traefik": true, "cnpg-system": true, "local-path-storage": true, "ceph-csi-rbd": true, "tulpar-check": true}
)

const (
	deliveryGroupSays = "must be an AD group's name: letters, digits, space, . _ and -, up to 64, no space at its ends"
	deliveryGroupDesc = "AD groups: letters, digits, spaces, `.`, `_` and `-`, up to 64 each (no comma or quote: " +
		"Argo CD's RBAC lines are CSV)."
)

func init() {
	resources = append(resources,
		func() resource.Resource { return &k8sDeliveryResource{base: needing("k8s", "k8s.delivery")} },
		func() resource.Resource {
			return &seedResource{base: needing("k8s", "k8s.delivery"), typeName: "_k8s_delivery_project",
				kind: "projects", title: "the delivery project", prefix: "/k8s/delivery/", keyRE: deliveryNameRE,
				keyDesc: "Up to 32 lower-case Latin letters, digits and `-`, a letter or a digit at its ends (not " +
					"`default` nor `new`): the names of its AppProject and ApplicationSet, its applications are " +
					"`<name>-<namespace>`. Changing it makes a new project.",
				keySays: "must be up to 32 lower-case Latin letters, digits and -, a letter or a digit at its ends",
				names:   "delivery projects have one set of names", waits: true, notes: true,
				check:   checkDeliveryProject, fields: deliveryProjectFields,
				desc: "A delivery project of Argo CD: the GitLab repositories it takes the applications from and the " +
					"namespaces it delivers them to — each directory `deploy/<namespace>` of its repositories is an " +
					"application in that namespace (a team adds one by a commit) —, how (automatic sync, self-heal, " +
					"prune, or a manual Sync) and when (sync windows), and the AD groups that may sync its " +
					"applications. A namespace belongs to one project only, never the platform's; a project may make " +
					"no cluster-wide object. Written whole: what the configuration leaves out is the site's default. " +
					"Deleting it takes its applications out of Argo CD; their workloads stay." + k8sDeliveryNeeds}
		})
}

var deliveryProjectFields = []bkField{
	{name: "repositories", kind: "list", required: true, re: deliveryRepoRE, unique: true, minItems: 1,
		reSays: "must be a GitLab project's path: group/project (without .git)",
		desc:   "The GitLab projects it takes from, `group/project` (without `.git`), 1–20; Argo CD gets read access by itself."},
	{name: "namespaces", kind: "list", required: true, re: deliveryNSRE, unique: true, minItems: 1,
		reSays: "must be a Kubernetes namespace: lower-case Latin letters, digits and -",
		desc: "The namespaces it delivers to, 1–50: each in one project only, never a namespace of the platform " +
			"(`kube-system`, `argocd`, `gitlab` and the others)."},
	{name: "sync", kind: "string", enum: []string{"auto", "manual"}, dflt: "auto",
		desc: "`auto` — each new commit is delivered by itself; `manual` — by the button Sync in Argo CD."},
	{name: "self_heal", kind: "bool", dflt: true,
		desc: "Manual edits in the cluster go back to the repository (acts with `sync = \"auto\"`)."},
	{name: "prune", kind: "bool", dflt: false, desc: "Objects deleted from the repository are deleted from the cluster."},
	{name: "windows", kind: "objects", dflt: []string{},
		desc: "Sync windows, up to 10, in the site's time zone: `allow` — delivery only in their time, `deny` — " +
			"not in their time.",
		sub: []bkField{
			{name: "kind", kind: "string", required: true, enum: []string{"allow", "deny"}, desc: "`allow` or `deny`."},
			{name: "schedule", kind: "string", required: true, re: deliveryCronRE,
				reSays: "must be five cron fields: minute hour day month weekday (0 22 * * 1-5)",
				desc:   "When it opens: five cron fields — minute, hour, day, month, weekday (`0 22 * * 1-5`)."},
			{name: "duration", kind: "string", required: true, re: deliveryDurationRE,
				reSays: "must be minutes or hours: 30m, 2h", desc: "How long it stays open: `30m`, `2h`."},
			{name: "manual_sync", kind: "bool", dflt: false,
				desc: "A manual Sync even when the window forbids delivery."},
		}},
	{name: "groups", kind: "set", re: deliveryGroupRE, reSays: deliveryGroupSays, dflt: []string{},
		desc: "The project's role — sync, actions and logs of its applications — for these " + deliveryGroupDesc +
			" Up to 20."},
}

// checkDeliveryProject: what the site would refuse, said at plan — a reserved name, a repository written with «.git»
// (the site keeps it without), a namespace of the platform.
func checkDeliveryProject(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	if n := cfgString(ctx, cfg, "name", diags); known(n) && (n.ValueString() == "default" || n.ValueString() == "new") {
		diags.AddAttributeError(path.Root("name"), "A reserved name",
			"«default» is taken by Argo CD's own project and «new» by the console: choose another.")
	}
	for _, f := range []string{"repositories", "namespaces"} {
		var list types.List
		diags.Append(cfg.GetAttribute(ctx, path.Root(f), &list)...)
		if !known(list) {
			continue
		}
		for i, v := range list.Elements() {
			s, ok := v.(types.String)
			if !ok || !known(s) {
				continue
			}
			switch {
			case f == "repositories" && strings.HasSuffix(s.ValueString(), ".git"):
				diags.AddAttributeError(path.Root(f).AtListIndex(i), "Without .git",
					fmt.Sprintf("Give %s without .git: the site keeps the project's path.", s.ValueString()))
			case f == "namespaces" && deliveryReserved[s.ValueString()]:
				diags.AddAttributeError(path.Root(f).AtListIndex(i), "A namespace of the platform",
					fmt.Sprintf("%s is a namespace of the platform: a team's applications are never delivered there.",
						s.ValueString()))
			}
		}
	}
}

// k8sDeliveryResource is Argo CD's settings (one object a site).
type k8sDeliveryResource struct{ base }

var (
	_ resource.ResourceWithImportState = &k8sDeliveryResource{}
)

type k8sDeliveryModel struct {
	ID           types.String `tfsdk:"id"`
	Enabled      types.Bool   `tfsdk:"enabled"`
	AdminGroups  types.List   `tfsdk:"admin_groups"`
	Deployed     types.Bool   `tfsdk:"deployed"`
	URL          types.String `tfsdk:"url"`
	HA           types.Bool   `tfsdk:"ha"`
	TokenExpires types.String `tfsdk:"token_expires"`
}

func (r *k8sDeliveryResource) Metadata(_ context.Context, req resource.MetadataRequest,
	resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_delivery"
}

func (r *k8sDeliveryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Argo CD's settings — one object a site: whether it is on and the AD groups of its " +
			"administrators, applied by the Argo CD part of the DevOps job. Argo CD is deployed while it is on, with " +
			"DevOps and GitLab; turned off, it is removed — its applications and projects —, the teams' workloads " +
			"stay. What the configuration leaves out stays as it acts. Destroying the resource gives the groups " +
			"back (`argocd-admins`) and leaves the switch as it is." + k8sDeliveryNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`delivery`."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Argo CD on (`true`; a cluster deployed before Tulpar 1.59 has it off until " +
					"turned on). Off — it is removed, the teams' workloads stay."},
			"admin_groups": schema.ListAttribute{ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "The administrators' " + deliveryGroupDesc + " Up to 20, each once " +
					"(`argocd-admins` by default — the site's domain has it). Other AD users get only their projects' " +
					"roles.",
				Validators: []validator.List{listvalidator.SizeAtMost(20), listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(deliveryGroupRE, deliveryGroupSays))}},
			"deployed": schema.BoolAttribute{Computed: true,
				MarkdownDescription: "Argo CD runs in the cluster: on, with DevOps and GitLab."},
			"url": schema.StringAttribute{Computed: true, MarkdownDescription: "Its address, `https://argocd.<domain>`."},
			"ha": schema.BoolAttribute{Computed: true,
				MarkdownDescription: "The high-availability mode (three workers or more)."},
			"token_expires": schema.StringAttribute{Computed: true,
				MarkdownDescription: "The end of GitLab's read token for Argo CD as the last check read it " +
					"(`YYYY-MM-DD`); renewed by the job under 60 days."},
		},
	}
}

// siteDelivery is what GET /k8s/delivery gives (the fields of the resource).
type siteDelivery struct {
	Enabled      bool     `json:"enabled"`
	AdminGroups  []string `json:"admin_groups"`
	Deployed     bool     `json:"deployed"`
	URL          *string  `json:"url"`
	HA           bool     `json:"ha"`
	TokenExpires *string  `json:"token_expires"`
}

func (r *k8sDeliveryResource) read(ctx context.Context, m *k8sDeliveryModel, p private, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/k8s/delivery"})
	if err != nil {
		if client.IsNotFound(err) {
			diags.AddError("Cannot read Argo CD's settings", "the site has no delivery through Argo CD (Tulpar "+
				"1.59.0 or later)")
			return
		}
		fail(diags, "Cannot read Argo CD's settings", err)
		return
	}
	var got siteDelivery
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read Argo CD's settings", err.Error())
		return
	}
	m.ID = types.StringValue("delivery")
	m.Enabled, m.Deployed, m.HA = types.BoolValue(got.Enabled), types.BoolValue(got.Deployed), types.BoolValue(got.HA)
	m.AdminGroups = stringList(got.AdminGroups)
	m.URL, m.TokenExpires = types.StringPointerValue(got.URL), types.StringPointerValue(got.TokenExpires)
	keepETag(ctx, p, resp.ETag, diags)
}

// body is what the configuration names (known values); the site keeps the rest.
func (r *k8sDeliveryResource) body(ctx context.Context, m k8sDeliveryModel, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{}
	if known(m.Enabled) {
		body["enabled"] = m.Enabled.ValueBool()
	}
	if known(m.AdminGroups) {
		groups := []string{}
		diags.Append(m.AdminGroups.ElementsAs(ctx, &groups, false)...)
		body["admin_groups"] = groups
	}
	return body
}

// put sends body (nothing named — nothing sent) and waits for the Argo CD part's job; its notes (Argo CD removed:
// the workloads stay) are warnings.
func (r *k8sDeliveryResource) put(ctx context.Context, body map[string]any, etag string, diags *diag.Diagnostics) {
	if len(body) == 0 || diags.HasError() {
		return
	}
	answer, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/k8s/delivery", Body: body, IfMatch: etag})
	if err != nil {
		fail(diags, "Cannot set Argo CD's settings", err)
		return
	}
	var said struct {
		Notes []string `json:"notes"`
	}
	if answer != nil && answer.JSON(&said) == nil {
		for _, n := range said.Notes {
			diags.AddWarning("Argo CD", n)
		}
	}
}

func (r *k8sDeliveryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan k8sDeliveryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := plan
	r.read(ctx, &probe, resp.Private, &resp.Diagnostics)
	r.put(ctx, r.body(ctx, plan, &resp.Diagnostics), etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m := plan
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sDeliveryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m k8sDeliveryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sDeliveryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan k8sDeliveryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, r.body(ctx, plan, &resp.Diagnostics), etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m := plan
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete gives the administrators' groups back and leaves the switch: turning Argo CD on or off is never a side
// effect of destroying the resource.
func (r *k8sDeliveryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, map[string]any{"admin_groups": []string{"argocd-admins"}}, etagOf(ctx, req.Private),
		&resp.Diagnostics)
}

func (r *k8sDeliveryResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	if req.ID != "delivery" {
		resp.Diagnostics.AddError("Bad import id", "Argo CD's settings are one object: import them as «delivery»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "delivery")...)
}
