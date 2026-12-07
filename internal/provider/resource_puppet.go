// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// Puppet of the console's section «Configurations and CI/CD» (Tulpar 1.35, the capability «cm»): the
// classification of a Puppet server — groups in order and the nodes' own settings, kept in the console and given to
// the server at each change (a server that did not take it: a warning, the change kept) — its environments (code in
// the console or from Git, deployed when they change, if asked) and its autosign policy.

var (
	puppetGroupRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,40}$`)
	puppetCertRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,252}$`)
	puppetEnvRE     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	puppetEnvOrNone = regexp.MustCompile(`^([a-z][a-z0-9_]{0,62})?$`)
	puppetPatternRE = regexp.MustCompile(`^[a-z0-9*?.\[\]_-]{1,253}$`)
	puppetRefRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,120}$`)
	cmNameOrNone    = regexp.MustCompile(`^([a-z][a-z0-9_-]{0,40})?$`)
)

const puppetScope = "The Puppet server — an instance of the service «Puppet» (`tulpar_service` of the kind " +
	"`puppet`). Changing it makes a new one."

// puppet is a resource of a Puppet server's.
func puppet(typeName, kind, title, desc string, fields []bkField) *seedResource {
	return &seedResource{base: needing("cm"), typeName: typeName, kind: kind, title: title, desc: desc + cmNeeds,
		prefix: "/cm/puppet/", scope: "instance", scopeDesc: puppetScope, scopeRE: serviceNameRE, notes: true,
		fields: fields}
}

func init() {
	resources = append(resources,
		func() resource.Resource {
			r := puppet("_puppet_group", "groups", "the Puppet group",
				"A group of the classification of a Puppet server: the nodes it takes (by name and by pattern), its "+
					"classes with their parameters, top-level parameters and environment. Groups apply in their "+
					"order — a later one overrides an earlier one; a new group comes last. The classification is "+
					"given to the server at each change.",
				[]bkField{
					{name: "description", kind: "string", dflt: "", re: upTo300,
						reSays: "must be up to 300 characters", desc: "What it is for."},
					{name: "nodes", kind: "set", dflt: []string{}, re: puppetCertRE, reSays: "must be a node's name",
						desc: "Nodes by their certificate's name (`web01.corp.example.kz`)."},
					{name: "patterns", kind: "set", dflt: []string{}, re: puppetPatternRE,
						reSays: "must be a name's pattern", desc: "Nodes by a pattern of their name (`web*`)."},
					{name: "environment", kind: "string", dflt: "", re: puppetEnvOrNone,
						reSays: "must be an environment's name", desc: "Their environment (none — not set)."},
					{name: "classes", kind: "string", dflt: "", re: noCR, reSays: saysNoCR,
						desc: "Classes, YAML as the site keeps it: a list of names or «class: parameters»."},
					{name: "parameters", kind: "string", dflt: "", re: noCR, reSays: saysNoCR,
						desc: "Top-level parameters, YAML."},
					{name: "order", kind: "int", readOnly: true, desc: "Its place in the order (1 — first)."},
				})
			r.keyRE, r.keySays = puppetGroupRE, "must be lower-case Latin letters, digits, - and _, a letter first"
			r.keyDesc = "The group (lower-case Latin letters, digits, `-`, `_`). Changing it makes a new one."
			r.names = "the groups of a Puppet server have one set of names"
			return r
		},
		func() resource.Resource {
			r := puppet("_puppet_node", "nodes", "the Puppet node's settings",
				"A node's own settings in the classification of a Puppet server — they override its groups'. "+
					"Destroying it removes them (the node and its certificate stay). The classification is given "+
					"to the server at each change.",
				[]bkField{
					{name: "environment", kind: "string", dflt: "", re: puppetEnvOrNone,
						reSays: "must be an environment's name", desc: "Its environment."},
					{name: "classes", kind: "string", dflt: "", re: noCR, reSays: saysNoCR,
						desc: "Its classes, YAML (as a group's)."},
					{name: "parameters", kind: "string", dflt: "", re: noCR, reSays: saysNoCR,
						desc: "Its top-level parameters, YAML."},
				})
			r.key, r.keyRE, r.keySays = "certname", puppetCertRE, "must be a certificate's name"
			r.keyDesc = "The node — its certificate's name (`web01.corp.example.kz`). Changing it makes a new one."
			r.names = "a node has one set of settings: import them to manage them"
			r.check = checkNodeSettings
			return r
		},
		func() resource.Resource {
			r := puppet("_puppet_environment", "environments", "the Puppet environment",
				"An environment of a Puppet server: its code kept in the console (`local`, a new one gets a "+
					"starter) or taken from Git with an Ansible credential of the kind `git`. With `deploy`, a "+
					"change deploys it — the server checks the code and switches to it at once — and the apply "+
					"waits for that. Destroying it removes it from the server first; `production` is not "+
					"destroyed.",
				[]bkField{
					{name: "source", kind: "string", dflt: "local", replace: true, enum: []string{"local", "git"},
						desc: "`local` (the code in the console) or `git`. Changing it makes a new one."},
					{name: "url", kind: "string", dflt: "", re: ansGitURLRE,
						reSays: "must be https://…, ssh://… or user@host:path", desc: "`git`: the repository."},
					{name: "ref", kind: "string", dflt: "main", re: puppetRefRE, reSays: "must be a branch or tag",
						desc: "`git`: the branch or tag."},
					{name: "credential", kind: "string", dflt: "", re: cmNameOrNone,
						reSays: "must be an Ansible credential's name",
						desc:   "`git`: an Ansible credential of the kind `git` (`tulpar_ansible_credential`)."},
					{name: "description", kind: "string", dflt: "", re: upTo300,
						reSays: "must be up to 300 characters", desc: "What it is for."},
					{name: "deploy", kind: "bool", local: true,
						desc: "A change (of it or of its files) deploys it, and the apply waits for the deployment."},
				})
			r.keyRE, r.keySays = puppetEnvRE, "must be lower-case Latin letters, digits and _, a letter first"
			r.keyDesc = "The environment (`production`, `test`). Changing it makes a new one."
			r.names = "the environments of a Puppet server have one set of names"
			r.files = &bkFiles{attr: "files", onlySource: "local",
				desc: "`local`: files of the code, path → content (`manifests/site.pp`, `data/common.yaml`); YAML and " +
					"a manifest's braces are checked, the server checks the rest when it deploys."}
			r.check = checkGitOnlyRef
			r.afterWrite = deployEnvironment
			return r
		},
		func() resource.Resource { return &autosignResource{base: needing("cm")} },
	)
}

// checkNodeSettings: a node's settings say something (empty ones are no settings: the site removes them).
func checkNodeSettings(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	for _, a := range []string{"environment", "classes", "parameters"} {
		var v types.String
		diags.Append(cfg.GetAttribute(ctx, path.Root(a), &v)...)
		if v.IsUnknown() || v.ValueString() != "" { // not known yet, or given (a null's value is "")
			return
		}
	}
	diags.AddError("No settings", "Give the node an environment, classes or parameters (none — destroy it).")
}

// checkGitOnlyRef: an environment's address, branch and credential are Git's (the site keeps a local one's as
// none and `main`).
func checkGitOnlyRef(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var src types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("source"), &src)...)
	if src.IsUnknown() || src.ValueString() == "git" { // a null source is local
		return
	}
	for _, a := range []string{"url", "ref", "credential"} {
		var v types.String
		diags.Append(cfg.GetAttribute(ctx, path.Root(a), &v)...)
		if !v.IsNull() && (v.IsUnknown() || (v.ValueString() != "" && !(a == "ref" && v.ValueString() == "main"))) {
			diags.AddAttributeError(path.Root(a), "Not of a local environment",
				a+" is a Git environment's (source = \"git\"): remove it.")
		}
	}
}

// deployEnvironment: an environment with deploy = true is deployed after its change; the apply waits.
func deployEnvironment(ctx context.Context, r *seedResource, name string, plan getter, diags *diag.Diagnostics) {
	var deploy types.Bool
	diags.Append(plan.GetAttribute(ctx, path.Root("deploy"), &deploy)...)
	if !deploy.ValueBool() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: r.path(name) + "/deploy",
		Body: map[string]any{}}); err != nil {
		fail(diags, "Cannot deploy "+r.title, err)
	}
}

// autosignResource is the autosign policy of a Puppet server: one per server, saved in the console and given to the
// server; destroying it turns autosigning off.
type autosignResource struct{ base }

var _ resource.ResourceWithImportState = &autosignResource{}

func (r *autosignResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_puppet_autosign"
}

func (r *autosignResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The autosign policy of a Puppet server: the agents' certificates signed by the site's " +
			"password (`secret`, the password the agents' installation gives them) for the names its patterns " +
			"allow, or by hand (`off`). Saved in the console, then given to the server (a server that did not take " +
			"it: a warning, the policy kept). Destroying it turns autosigning off." + cmNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "Its `instance`."},
			"instance": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: puppetScope,
				Validators: []validator.String{stringvalidator.RegexMatches(serviceNameRE, "must be an instance's name")}},
			"mode": schema.StringAttribute{Required: true, MarkdownDescription: "`secret` or `off`.",
				Validators: []validator.String{stringvalidator.OneOf("secret", "off")}},
			"patterns": schema.SetAttribute{ElementType: types.StringType, Optional: true, Computed: true,
				Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				MarkdownDescription: "`secret`: only names that match one of these (`*.corp.example.kz`); none — any.",
				Validators: []validator.Set{setvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(puppetPatternRE, "must be a name's pattern"))}},
		},
	}
}

func (r *autosignResource) put(ctx context.Context, inst, mode string, patterns []string, diags *diag.Diagnostics) {
	if !r.ready(ctx, diags) {
		return
	}
	answer, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: "/cm/puppet/" + url.PathEscape(inst) + "/autosign",
		Body: map[string]any{"mode": mode, "patterns": patterns}})
	if err != nil {
		fail(diags, "Cannot save the autosign policy", err)
		return
	}
	var said struct {
		Notes []string `json:"notes"`
	}
	if answer.JSON(&said) == nil {
		for _, n := range said.Notes {
			diags.AddWarning("The site's note", n)
		}
	}
}

type autosignModel struct {
	ID       types.String `tfsdk:"id"`
	Instance types.String `tfsdk:"instance"`
	Mode     types.String `tfsdk:"mode"`
	Patterns types.Set    `tfsdk:"patterns"`
}

func (r *autosignResource) write(ctx context.Context, plan getter, diags *diag.Diagnostics) autosignModel {
	var m autosignModel
	diags.Append(plan.(interface {
		Get(context.Context, any) diag.Diagnostics
	}).Get(ctx, &m)...)
	patterns := []string{}
	diags.Append(m.Patterns.ElementsAs(ctx, &patterns, false)...)
	if !diags.HasError() {
		r.put(ctx, m.Instance.ValueString(), m.Mode.ValueString(), patterns, diags)
	}
	m.ID = m.Instance
	return m
}

func (r *autosignResource) read(ctx context.Context, m *autosignModel, diags *diag.Diagnostics) bool {
	if !r.ready(ctx, diags) {
		return true
	}
	resp, err := r.c.Do(ctx, client.Request{Path: "/cm/puppet/" + url.PathEscape(m.Instance.ValueString()) +
		"/autosign"})
	if client.IsNotFound(err) {
		return false
	}
	if err != nil {
		fail(diags, "Cannot read the autosign policy", err)
		return true
	}
	var got struct {
		Mode     string   `json:"mode"`
		Patterns []string `json:"patterns"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the autosign policy", err.Error())
		return true
	}
	if got.Patterns == nil {
		got.Patterns = []string{}
	}
	s, d := types.SetValueFrom(ctx, types.StringType, got.Patterns)
	diags.Append(d...)
	m.ID, m.Mode, m.Patterns = m.Instance, types.StringValue(got.Mode), s
	return true
}

func (r *autosignResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	m := r.write(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *autosignResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m autosignModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *autosignResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	m := r.write(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *autosignResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m autosignModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		r.put(ctx, m.Instance.ValueString(), "off", []string{}, &resp.Diagnostics)
	}
}

func (r *autosignResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	if !serviceNameRE.MatchString(req.ID) {
		resp.Diagnostics.AddError("Bad import ID", fmt.Sprintf("Import the autosign policy as its Puppet server's "+
			"name, not %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("instance"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
