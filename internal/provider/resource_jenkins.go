// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Jenkins of the console's section «Configurations and CI/CD» (Tulpar 1.35, the capability «cm»): the pipelines of
// an instance of the service «Jenkins» — each a job of Jenkins, saved there first — and its credentials, written to
// Jenkins and never read back. A build is an action of the API (`POST …/pipelines/{name}/run`), not a resource.

var (
	jobRE        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	jenkinsCred  = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]{0,63})?$`)
	jenkinsParam = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	// Jenkins' cron: lines of five fields (H allowed), kept by the site without the spaces around them
	jenkinsCron   = regexp.MustCompile(`^([A-Za-z0-9*/,#-]([A-Za-z0-9*/,# \n-]{0,298}[A-Za-z0-9*/,#-])?)?$`)
	jenkinsRef    = regexp.MustCompile(`^[A-Za-z0-9*][A-Za-z0-9._/*-]{0,120}$`)
	jenkinsPath   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,200}$`)
	jenkinsChoice = regexp.MustCompile(`^[^\s]([^\r\n]*[^\s])?$`)
	jenkinsUserRE = regexp.MustCompile(`^([^\s]([^\r\n]{0,198}[^\s])?)?$`)
	noCR          = regexp.MustCompile(`^[^\r]*$`)
	upTo300       = regexp.MustCompile(`(?s)^.{0,300}$`)
	upTo500       = regexp.MustCompile(`(?s)^.{0,500}$`)
	upTo1000      = regexp.MustCompile(`(?s)^.{0,1000}$`)
)

const (
	jenkinsScope = "The instance of the service «Jenkins» (`tulpar_service` of the kind `jenkins`). Changing it " +
		"makes a new one."
	saysNoCR = "must have LF line ends (no CR)"
)

func init() {
	resources = append(resources,
		func() resource.Resource {
			return &seedResource{base: needing("cm"), typeName: "_jenkins_pipeline", kind: "pipelines",
				title: "the Jenkins pipeline",
				desc: "A pipeline of Jenkins defined in the console: its Jenkinsfile written here (`inline`) or taken " +
					"from Git, its parameters, triggers and retention. It is saved in Jenkins first, as a job of " +
					"its own: Jenkins' refusal leaves the console as it was. A job made in Jenkins not by the " +
					"console is not taken over. A build is an action of the API " +
					"(`POST /cm/jenkins/{instance}/pipelines/{name}/run`)." + cmNeeds,
				prefix: "/cm/jenkins/", scope: "instance", scopeDesc: jenkinsScope, scopeRE: serviceNameRE,
				keyRE: jobRE, keySays: "must be Latin letters, digits, ., _ and -, a letter or digit first",
				keyDesc: "The pipeline — its job's name in Jenkins (up to 64 Latin letters, digits, `.`, `_`, " +
					"`-`). Changing it makes a new one.",
				names: "a pipeline's name is its job's in Jenkins: a job made there not by the console is not " +
					"taken over (delete it in Jenkins or choose another name)",
				check: checkPipeline,
				fields: []bkField{
					{name: "source", kind: "string", dflt: "inline", enum: []string{"inline", "git"},
						desc: "`inline` (the Jenkinsfile in `script`) or `git`."},
					{name: "script", kind: "string", dflt: "", re: noCR, reSays: saysNoCR,
						desc: "`inline`: the Jenkinsfile (up to 256 KiB)."},
					{name: "url", kind: "string", dflt: "", re: ansGitURLRE,
						reSays: "must be https://…, ssh://… or user@host:path", desc: "`git`: the repository."},
					{name: "branch", kind: "string", dflt: "*/main", re: jenkinsRef,
						reSays: "must be a branch: */main", desc: "`git`: the branch."},
					{name: "credential", kind: "string", dflt: "", re: jenkinsCred,
						reSays: "must be a Jenkins credential's id",
						desc:   "`git`: a Jenkins credential (`tulpar_jenkins_credential`)."},
					{name: "script_path", kind: "string", dflt: "Jenkinsfile", re: jenkinsPath,
						reSays: "must be a relative path without ..", desc: "`git`: the Jenkinsfile's path in it."},
					{name: "cron", kind: "string", dflt: "", re: jenkinsCron,
						reSays: "must be lines of Jenkins' cron (five fields, H allowed), no spaces around them",
						desc:   "Builds by time: lines of Jenkins' cron (`H 2 * * *`)."},
					{name: "poll", kind: "string", dflt: "", re: jenkinsCron,
						reSays: "must be lines of Jenkins' cron, no spaces around them",
						desc:   "`git`: polling the repository, as `cron`."},
					{name: "keep", kind: "int", dflt: int64(0), min: 0, max: 1000,
						desc: "Builds kept (0 — all, up to 1000)."},
					{name: "concurrent", kind: "bool", dflt: false, desc: "Builds may run at once."},
					{name: "description", kind: "string", dflt: "", re: upTo500, reSays: "must be up to 500 characters",
						desc: "What it is for."},
					{name: "enabled", kind: "bool", dflt: true, desc: "Jenkins builds it (`false` — kept, disabled)."},
					{name: "params", kind: "objects", dflt: []string{},
						desc: "Its parameters, in the order the build form shows them.", sub: []bkField{
							{name: "name", kind: "string", required: true, re: jenkinsParam,
								reSays: "must be Latin letters, digits and _, a letter or _ first",
								desc:   "The parameter."},
							{name: "type", kind: "string", dflt: "string",
								enum: []string{"string", "text", "boolean", "choice", "password"},
								desc: "`string`, `text`, `boolean`, `choice` or `password`."},
							{name: "default", kind: "string", dflt: "", re: upTo1000,
								reSays: "must be up to 1000 characters",
								desc: "Its default: `boolean` — `true` or `false` (given); `choice` — none (the first " +
									"choice); `password` — none (Jenkins keeps it)."},
							{name: "choices", kind: "list", re: jenkinsChoice,
								reSays: "must be a line without spaces around it",
								desc:   "`choice`: the choices (up to 100), the first the default."},
							{name: "description", kind: "string", dflt: "", re: upTo300,
								reSays: "must be up to 300 characters", desc: "What it is."},
						}},
				},
			}
		},
		func() resource.Resource {
			return &seedResource{base: needing("cm"), typeName: "_jenkins_credential", kind: "credentials",
				title: "the Jenkins credential",
				desc: "A credential of Jenkins: a user and a password (`userpass`), a secret text (`secret`) or an " +
					"SSH key (`ssh`). It goes to Jenkins only — the console keeps none — and is never read back; " +
					"any change of it makes it anew with `secret_wo` (Terraform 1.11+ or OpenTofu 1.11+). The " +
					"platform's own (`tulpar-agents`) is not managed." + cmNeeds,
				prefix: "/cm/jenkins/", scope: "instance", scopeDesc: jenkinsScope, scopeRE: serviceNameRE,
				keyRE: jobRE, keySays: "must be Latin letters, digits, ., _ and -",
				keyDesc: "The credential's id in Jenkins (`gitlab`) — what a pipeline's `credential` names. Changing " +
					"it makes a new one.",
				names: "the credentials of a Jenkins have one set of ids",
				check: checkJenkinsCredential,
				fields: []bkField{
					{name: "kind", kind: "string", required: true, replace: true,
						enum: []string{"userpass", "secret", "ssh"}, desc: "`userpass`, `secret` or `ssh`."},
					{name: "user", kind: "string", dflt: "", replace: true, notRead: true, re: jenkinsUserRE,
						reSays: "must be up to 200 characters, no spaces around it",
						desc:   "`userpass`, `ssh`: the user (Jenkins does not tell it back: kept as given)."},
					{name: "description", kind: "string", dflt: "", replace: true, re: upTo300,
						reSays: "must be up to 300 characters", desc: "What it is for."},
				},
				inline: &bkInline{attr: "secret_wo", version: "secret_wo_version", field: "secret",
					set: "secret_set", replaces: true, required: true,
					desc: "The secret: the password, the secret text or the SSH private key."},
				// the API names a credential by its id and does not say it holds its secret — it always does
				flatten: func(got map[string]any) { got["name"], got["secret_set"] = got["id"], true },
			}
		},
	)
}

// checkPipeline: a parameter Jenkins and the site would keep otherwise than given is refused at the plan — a
// flag's default not `true`/`false`, a password's or a choice's default, choices of what is not a choice, a choice
// without them, a repeated name.
func checkPipeline(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var params types.List
	diags.Append(cfg.GetAttribute(ctx, path.Root("params"), &params)...)
	if !known(params) || params.IsNull() {
		return
	}
	seen := map[string]bool{}
	for i, e := range params.Elements() {
		o, ok := e.(types.Object)
		if !ok || !known(o) || o.IsNull() {
			continue
		}
		at, p := o.Attributes(), path.Root("params").AtListIndex(i)
		str := func(k, none string) (string, bool) {
			s, ok := at[k].(types.String)
			if !ok || s.IsUnknown() {
				return "", false
			}
			if s.IsNull() {
				return none, true
			}
			return s.ValueString(), true
		}
		if name, ok := str("name", ""); ok && name != "" {
			if seen[name] {
				diags.AddAttributeError(p.AtName("name"), "A repeated parameter", "The parameter "+name+
					" is named twice.")
			}
			seen[name] = true
		}
		typ, tk := str("type", "string")
		def, dk := str("default", "")
		choices, _ := at["choices"].(types.List)
		if !tk {
			continue
		}
		switch {
		case typ == "boolean" && dk && def != "true" && def != "false":
			diags.AddAttributeError(p.AtName("default"), "A flag's default",
				"Give a boolean parameter its default: \"true\" or \"false\".")
		case (typ == "password" || typ == "choice") && dk && def != "":
			diags.AddAttributeError(p.AtName("default"), "No default", "A "+typ+" parameter has no default "+
				"here (a choice's is its first choice; Jenkins keeps a password's): leave default out.")
		}
		if choices.IsUnknown() {
			continue
		}
		n := len(choices.Elements()) // none given — none
		switch {
		case typ == "choice" && n == 0:
			diags.AddAttributeError(p.AtName("choices"), "No choices", "Give a choice parameter its choices.")
		case typ == "choice" && n > 100:
			diags.AddAttributeError(p.AtName("choices"), "Too many choices", "A choice parameter has up to 100.")
		case typ != "choice" && !choices.IsNull():
			diags.AddAttributeError(p.AtName("choices"), "Not a choice", "Only a choice parameter has choices.")
		}
	}
}

// checkJenkinsCredential: a user and a password, an SSH key — with their user; a secret text — without one.
func checkJenkinsCredential(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var kind, user types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("kind"), &kind)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("user"), &user)...)
	if !known(kind) || user.IsUnknown() {
		return
	}
	given := !user.IsNull() && user.ValueString() != ""
	switch {
	case kind.ValueString() == "secret" && given:
		diags.AddAttributeError(path.Root("user"), "Not of a secret text", "A secret text has no user: remove it.")
	case kind.ValueString() != "secret" && !given:
		diags.AddAttributeError(path.Root("user"), "Missing user",
			"A "+kind.ValueString()+" credential needs its user.")
	}
}
