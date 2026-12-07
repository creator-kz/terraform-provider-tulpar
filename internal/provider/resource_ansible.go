// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ansible's definitions of the console's section «Configurations and CI/CD» (Tulpar 1.35, the capability «cm»):
// inventories, credentials, projects, templates and schedules, each kept in the console's store and written whole
// under `If-Match` (`/cm/ansible/{kind}/{name}`). The site's answer carries every field: a field left out of the
// configuration is the site's default — taken out, it is set back. A run of a template or a command is an action of
// the API (`POST /cm/ansible/templates/{name}/run`), not a resource.

var (
	cmNameRE      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,40}$`)
	ansHostRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	ansGroupRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,40}$`)
	ansAddrRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)
	ansTagRE      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,63}$`)
	ansClusterRE  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	ansPatternRE  = regexp.MustCompile(`^[A-Za-z0-9_.*:&!,\[\]-]{0,500}$`)
	ansPlaybookRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,200}\.ya?ml$`)
	ansGitURLRE   = regexp.MustCompile(`^(|https://[^\s"'<>]{4,500}|ssh://[^\s"'<>]{4,500}|[A-Za-z0-9._-]{1,64}@` +
		`[A-Za-z0-9.-]{1,253}:[^\s"'<>]{1,400})$`)
	cronRE = regexp.MustCompile(`^\S+(\s+\S+){4}$`)
)

const (
	cmNeeds   = " Needs Tulpar 1.35.0+ and the licence's function «cm»."
	ansNames  = "the definitions of one kind have one set of names"
	ansKeyDsc = "Lower-case Latin letters, digits, `_` and `-`, a letter first (up to 41). Changing it makes a new one."
	ansKeySay = "must be lower-case Latin letters, digits, _ and -, a letter first"
)

// ansible is a definition of Ansible's resource.
func ansible(typeName, kind, title, desc string, fields []bkField) *seedResource {
	return &seedResource{base: needing("cm"), typeName: typeName, kind: kind, title: title, desc: desc + cmNeeds,
		prefix: "/cm/ansible/", keyRE: cmNameRE, keyDesc: ansKeyDsc, keySays: ansKeySay, names: ansNames,
		fields: fields}
}

func init() {
	resources = append(resources,
		func() resource.Resource {
			return ansible("_ansible_inventory", "inventories", "the Ansible inventory",
				"An inventory of Ansible: its hosts and groups with their variables, and — when asked — the site's "+
					"own (`platform`: the hypervisors and the controllers) and its VMs (`cluster_vms`, filtered by "+
					"tags and clusters) put in at each run. It is not deleted while a template names it.",
				[]bkField{
					{name: "description", kind: "string", dflt: "", re: upTo300, reSays: "must be up to 300 characters",
						desc: "What it is for."},
					{name: "vars", kind: "string", dflt: "", desc: "Variables of all its hosts, YAML (`ntp: 10.0.0.1`)."},
					{name: "platform", kind: "bool", dflt: false,
						desc: "The site's hypervisors and controllers are in it (groups of the platform)."},
					{name: "cluster_vms", kind: "bool", dflt: false,
						desc: "The site's VMs are in it at each run (grouped by cluster, pool and tag)."},
					{name: "vm_tags", kind: "set", dflt: []string{}, re: ansTagRE, reSays: "must be a tag",
						desc: "`cluster_vms`: only the VMs with one of these tags."},
					{name: "vm_clusters", kind: "set", dflt: []string{}, re: ansClusterRE,
						reSays: "must be a cluster's name", desc: "`cluster_vms`: only the VMs of these clusters."},
					{name: "hosts", kind: "objectset", dflt: []string{}, desc: "Its hosts.", sub: []bkField{
						{name: "name", kind: "string", required: true, re: ansHostRE,
							reSays: "must be Latin letters, digits, ., _ and -", desc: "The host's name in Ansible."},
						{name: "address", kind: "string", nonEmpty: true, re: ansAddrRE,
							reSays: "must be an address or a DNS name", desc: "Its address (`ansible_host`)."},
						{name: "vars", kind: "string", nonEmpty: true, desc: "Its variables, YAML."},
						{name: "groups", kind: "set", minItems: 1, re: ansGroupRE, reSays: "must be a group's name",
							desc: "The groups it is in (each a group of `groups`)."},
					}},
					{name: "groups", kind: "objectset", dflt: []string{}, desc: "Its groups.", sub: []bkField{
						{name: "name", kind: "string", required: true, re: ansGroupRE,
							reSays: "must be Latin letters, digits and _, a letter or _ first (not all or ungrouped)",
							desc:   "The group."},
						{name: "vars", kind: "string", nonEmpty: true, desc: "Its variables, YAML."},
						{name: "children", kind: "set", minItems: 1, re: ansGroupRE,
							reSays: "must be a group's name", desc: "The groups nested in it."},
					}},
				})
		},
		func() resource.Resource {
			r := ansible("_ansible_credential", "credentials", "the Ansible credential",
				"A credential of Ansible: an SSH key (`ssh`, with the user on the hosts), a sudo password "+
					"(`become`), a Vault password (`vault`) or access to Git (`git`, for projects and Puppet "+
					"environments). Its secret is written, never read back; the console seals it with its key. It is "+
					"not deleted while a template, a project or a Puppet environment names it.",
				[]bkField{
					{name: "kind", kind: "string", required: true, replace: true,
						enum: []string{"ssh", "become", "vault", "git"}, desc: "`ssh`, `become`, `vault` or `git`."},
					{name: "user", kind: "string", dflt: "",
						desc: "`ssh`: the user on the hosts (required); `git`: the user of the Git server."},
					{name: "description", kind: "string", dflt: "", re: upTo300, reSays: "must be up to 300 characters",
						desc: "What it is for."},
					{name: "generate_key", kind: "bool", createOnly: true, replace: true,
						desc: "`ssh`: the console makes the key pair when the credential is made; its public key is " +
							"`public_key` (put it on the hosts). Changing it makes a new credential."},
					{name: "public_key", kind: "string", readOnly: true, desc: "`ssh`: the public key of the pair."},
				})
			r.prepare = func(_ string, body map[string]any) { // the API's name of the field
				if v, ok := body["generate_key"]; ok {
					delete(body, "generate_key")
					body["generate"] = v
				}
			}
			r.inline = &bkInline{attr: "secret_wo", version: "secret_wo_version", field: "secret", set: "secret_set",
				desc: "The secret: the SSH private key (OpenSSH or PEM without a passphrase), the sudo or Vault " +
					"password, the Git token or password (up to 16 KiB)."}
			r.check = checkCredential
			return r
		},
		func() resource.Resource {
			r := ansible("_ansible_project", "projects", "the Ansible project",
				"A project of Ansible: its playbooks and roles kept in the console (`local`, a new one gets a "+
					"starter `site.yml`) or taken from Git at each run (`git`). It is not deleted while a template "+
					"names it.",
				[]bkField{
					{name: "source", kind: "string", dflt: "local", replace: true, enum: []string{"local", "git"},
						desc: "`local` (the files in the console) or `git`. Changing it makes a new project."},
					{name: "url", kind: "string", dflt: "", re: ansGitURLRE,
						reSays: "must be https://…, ssh://… or user@host:path", desc: "`git`: the repository."},
					{name: "branch", kind: "string", computed: true, desc: "`git`: the branch or tag (`main`)."},
					{name: "credential", kind: "string", dflt: "", desc: "`git`: an Ansible credential of the kind `git`."},
					{name: "description", kind: "string", dflt: "", re: upTo300, reSays: "must be up to 300 characters",
						desc: "What it is for."},
				})
			r.files = &bkFiles{attr: "files", onlySource: "local",
				desc: "`local`: files of the project, path → content (`roles/web/tasks/main.yml`); YAML is checked."}
			r.check = checkGitOnly
			return r
		},
		func() resource.Resource {
			r := ansible("_ansible_template", "templates", "the Ansible template",
				"A template of Ansible: which playbook of which project runs over which inventory, with what. A run "+
					"is an action of the API (`POST /cm/ansible/templates/{name}/run`). It is not deleted while a "+
					"schedule names it.",
				[]bkField{
					{name: "project", kind: "string", required: true, re: cmNameRE, reSays: ansKeySay,
						desc: "The project."},
					{name: "playbook", kind: "string", required: true, re: ansPlaybookRE,
						reSays: "must be a .yml or .yaml file of the project", desc: "The playbook (`site.yml`)."},
					{name: "inventory", kind: "string", required: true, re: cmNameRE, reSays: ansKeySay,
						desc: "The inventory."},
					{name: "limit", kind: "string", dflt: "", re: ansPatternRE,
						reSays: "must be a host pattern of Ansible", desc: "Hosts of the inventory only (`web:&prod`)."},
					{name: "tags", kind: "set", dflt: []string{}, re: ansTagRE, reSays: "must be a tag",
						desc: "Only the tasks with these tags."},
					{name: "skip_tags", kind: "set", dflt: []string{}, re: ansTagRE, reSays: "must be a tag",
						desc: "Not the tasks with these tags."},
					{name: "extra_vars", kind: "string", dflt: "", desc: "Extra variables, YAML."},
					{name: "check", kind: "bool", dflt: false, desc: "A dry run (`--check`)."},
					{name: "diff", kind: "bool", dflt: false, desc: "Show the changes (`--diff`)."},
					{name: "become", kind: "bool", dflt: false, desc: "Run as root (`--become`)."},
					{name: "forks", kind: "int", dflt: int64(5), min: 1, max: 200, desc: "Hosts at once (1–200)."},
					{name: "verbosity", kind: "int", dflt: int64(0), min: 0, max: 4, desc: "The log's detail (0–4)."},
					{name: "credentials", kind: "set", dflt: []string{}, re: cmNameRE, reSays: ansKeySay,
						desc: "Ansible credentials, one of each kind (not `git`)."},
					{name: "runner", kind: "string", dflt: "",
						desc: "A runner of the service «Ansible» (none — the first healthy one)."},
					{name: "description", kind: "string", dflt: "", re: upTo300, reSays: "must be up to 300 characters",
						desc: "What it is for."},
					{name: "ask_limit", kind: "bool", dflt: false, desc: "A run may give its own `limit`."},
					{name: "ask_vars", kind: "bool", dflt: false, desc: "A run may give its own `extra_vars`."},
				})
			r.flatten = func(got map[string]any) { // the site keeps the tags as one line: «db,web»
				for _, k := range []string{"tags", "skip_tags"} {
					if s, ok := got[k].(string); ok {
						got[k] = splitTags(s)
					}
				}
			}
			return r
		},
		func() resource.Resource {
			return ansible("_ansible_schedule", "schedules", "the Ansible schedule",
				"A schedule of an Ansible template: the console runs it at the times its cron gives (the "+
					"controller's time zone).",
				[]bkField{
					{name: "template", kind: "string", required: true, re: cmNameRE, reSays: ansKeySay,
						desc: "The template."},
					{name: "cron", kind: "string", required: true, re: cronRE,
						reSays: "must be five fields of cron: 0 2 * * *", desc: "When: cron's five fields (`0 2 * * *`)."},
					{name: "enabled", kind: "bool", dflt: true, desc: "It runs (`false` — kept, not run)."},
					{name: "check", kind: "bool", dflt: false, desc: "Its runs are dry (`--check`)."},
				})
		},
	)
}

// splitTags: the site's «db,web» as a set's items.
func splitTags(s string) []any {
	out := []any{}
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// checkCredential: a key pair is made for an SSH credential only, and not with a secret given.
func checkCredential(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var kind types.String
	var gen types.Bool
	var secret types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("kind"), &kind)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("generate_key"), &gen)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("secret_wo"), &secret)...)
	if !gen.ValueBool() {
		return
	}
	if known(kind) && !kind.IsNull() && kind.ValueString() != "ssh" {
		diags.AddAttributeError(path.Root("generate_key"), "No key pair for this kind",
			"Only a credential of the kind `ssh` has a key pair the console makes: remove generate_key.")
	}
	if !secret.IsNull() {
		diags.AddAttributeError(path.Root("secret_wo"), "A secret and a generated key",
			"generate_key makes the private key: remove secret_wo, or generate_key to give the key yourself.")
	}
}

// checkGitOnly: a project's address, branch and credential are Git's (a local one keeps none of them).
func checkGitOnly(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var src types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("source"), &src)...)
	if !known(src) || (!src.IsNull() && src.ValueString() == "git") {
		return
	}
	for _, a := range []string{"url", "branch", "credential"} {
		var v types.String
		diags.Append(cfg.GetAttribute(ctx, path.Root(a), &v)...)
		if !v.IsNull() && (!known(v) || v.ValueString() != "") {
			diags.AddAttributeError(path.Root(a), "Not of a local project",
				a+" is a Git project's (source = \"git\"): remove it.")
		}
	}
}
