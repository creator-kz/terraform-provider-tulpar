// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The hosts of an inventory are a set: the site keeps them sorted by name, a configuration in any order plans no
// change; a field of a host the site keeps empty («vars»: "") reads as not given.
func TestAnsibleHostsAreASet(t *testing.T) {
	ctx := context.Background()
	var diags diag.Diagnostics
	f := ansibleField(t, "_ansible_inventory", "hosts")
	got := attrValue(ctx, f, []any{
		map[string]any{"name": "web02", "address": "10.1.0.12", "vars": "", "groups": []any{}},
		map[string]any{"name": "web01", "address": "10.1.0.11", "vars": "port: 80", "groups": []any{"web"}},
	}, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	ot := f.attrType().(types.SetType).ElemType.(types.ObjectType)
	obj := func(name, addr string, vars attr.Value, groups attr.Value) attr.Value {
		return types.ObjectValueMust(ot.AttrTypes, map[string]attr.Value{"name": types.StringValue(name),
			"address": types.StringValue(addr), "vars": vars, "groups": groups})
	}
	want := types.SetValueMust(ot, []attr.Value{
		obj("web01", "10.1.0.11", types.StringValue("port: 80"),
			types.SetValueMust(types.StringType, []attr.Value{types.StringValue("web")})),
		obj("web02", "10.1.0.12", types.StringNull(), types.SetNull(types.StringType)),
	})
	if !got.Equal(want) {
		t.Fatalf("hosts:\n%v\nwant\n%v", got, want)
	}
}

func ansibleField(t *testing.T, typeName, name string) bkField {
	t.Helper()
	for _, mk := range resources {
		r, ok := mk().(*seedResource)
		if !ok || r.typeName != typeName {
			continue
		}
		for _, f := range r.fields {
			if f.name == name {
				return f
			}
		}
	}
	t.Fatalf("no field %s of %s", name, typeName)
	return bkField{}
}

func inventoryCfg(hosts string) string {
	return fmt.Sprintf(`
resource "tulpar_ansible_inventory" "acc" {
  name        = "acc-shop"
  description = "the shop"
  vars        = "ntp: 10.0.0.1"
  groups = [
    { name = "db" },
    { name = "web", vars = "http_port: 8080" },
  ]
  hosts = [%s]
}`, hosts)
}

// TestAccAnsibleInventory: an inventory with its hosts and groups, changed in place (a host added, the order of the
// configuration none of the site's), imported; a host's group that does not exist is the site's refusal.
func TestAccAnsibleInventory(t *testing.T) {
	two := `
    { name = "web02", address = "10.1.0.12", groups = ["web"] },
    { name = "db01", address = "10.1.0.21", groups = ["db"], vars = "role: primary" },`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/ansible/inventories/acc-shop"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_ansible_inventory" "long" {
  name        = "acc-long"
  description = "` + strings.Repeat("d", 301) + `"
}`, PlanOnly: true, ExpectError: regexpMust(`must be up to 300 characters`)},
			{Config: inventoryCfg(two), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ansible_inventory.acc", "id", "acc-shop"),
				resource.TestCheckResourceAttr("tulpar_ansible_inventory.acc", "hosts.#", "2"),
				resource.TestCheckTypeSetElemNestedAttrs("tulpar_ansible_inventory.acc", "hosts.*",
					map[string]string{"name": "db01", "vars": "role: primary"}),
				resource.TestCheckResourceAttr("tulpar_ansible_inventory.acc", "platform", "false"),
			)},
			{Config: inventoryCfg(two + `
    { name = "web01", address = "10.1.0.11", groups = ["web"] },`), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_ansible_inventory.acc",
					plancheck.ResourceActionUpdate)}},
				Check: resource.TestCheckResourceAttr("tulpar_ansible_inventory.acc", "hosts.#", "3")},
			{ResourceName: "tulpar_ansible_inventory.acc", ImportState: true, ImportStateId: "acc-shop",
				ImportStateVerify: true},
			{Config: inventoryCfg(`{ name = "x1", groups = ["nosuch"] },`),
				ExpectError: regexpMust(`(?s)нет группы nosuch|no group nosuch`)},
		},
	})
}

func credentialCfg(version int) string {
	return fmt.Sprintf(`
resource "tulpar_ansible_credential" "vault" {
  name              = "acc-vault"
  kind              = "vault"
  description       = "the vault's password"
  secret_wo         = "Acc-vault-pass-%d"
  secret_wo_version = %d
}

resource "tulpar_ansible_credential" "key" {
  name         = "acc-key"
  kind         = "ssh"
  user         = "deploy"
  generate_key = true
}`, version, version)
}

// TestAccAnsibleCredentialSecret: a secret is write-only — written when made and when its version changes, never in
// the state nor in the API's answers; a key pair the console makes answers its public key (Terraform 1.11+).
func TestAccAnsibleCredentialSecret(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/cm/ansible/credentials/acc-vault", "/cm/ansible/credentials/acc-key"),
		Steps: []resource.TestStep{
			{Config: credentialCfg(1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ansible_credential.vault", "secret_set", "true"),
				resource.TestCheckNoResourceAttr("tulpar_ansible_credential.vault", "secret_wo"),
				resource.TestCheckResourceAttr("tulpar_ansible_credential.key", "secret_set", "true"),
				resource.TestCheckResourceAttrWith("tulpar_ansible_credential.key", "public_key",
					func(v string) error {
						if !strings.HasPrefix(v, "ssh-ed25519 ") && !strings.HasPrefix(v, "ssh-rsa ") {
							return fmt.Errorf("not a public key: %q", v)
						}
						return nil
					}),
				func(_ *terraform.State) error {
					var got map[string]any
					testAccGet(t, "/cm/ansible/credentials/acc-vault", &got)
					if strings.Contains(fmt.Sprint(got), "Acc-vault-pass") || got["secret"] != nil {
						return fmt.Errorf("the API answers the secret: %v", got)
					}
					return nil
				},
			)},
			{ResourceName: "tulpar_ansible_credential.vault", ImportState: true, ImportStateId: "acc-vault",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secret_wo_version"}},
			{Config: credentialCfg(2), Check: resource.TestCheckResourceAttr("tulpar_ansible_credential.vault",
				"secret_wo_version", "2")},
		},
	})
}

const projectCfg = `
resource "tulpar_ansible_project" "acc" {
  name  = "acc-base"
  files = {
    "site.yml"                 = "- hosts: all\n  roles: [web]\n"
    "roles/web/tasks/main.yml" = "%s"
  }
}`

// TestAccAnsibleProjectFiles: a local project's files are the resource's — written, changed, the one taken out
// removed; the starter and the files it does not name are left; a Git project has no files.
func TestAccAnsibleProjectFiles(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/ansible/projects/acc-base"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_ansible_project" "crlf" {
  name  = "acc-crlf"
  files = { "site.yml" = "- hosts: all\r\n" }
}`, PlanOnly: true, ExpectError: regexpMust(`CRLF line ends`)},
			{Config: `
resource "tulpar_ansible_project" "git" {
  name   = "acc-git"
  source = "git"
  url    = "https://git.example.kz/ops/site.git"
  files  = { "site.yml" = "x" }
}`, ExpectError: regexpMust(`No files for this source`)},
			{Config: fmt.Sprintf(projectCfg, `- ansible.builtin.ping:\n`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ansible_project.acc", "source", "local"),
				resource.TestCheckResourceAttr("tulpar_ansible_project.acc", "files.%", "2"),
				func(_ *terraform.State) error {
					var got struct {
						Items []string `json:"items"`
					}
					testAccGet(t, "/cm/ansible/projects/acc-base/files", &got)
					if strings.Join(got.Items, " ") != "roles/web/tasks/main.yml site.yml" {
						return fmt.Errorf("files: %v", got.Items)
					}
					return nil
				},
			)},
			{Config: fmt.Sprintf(projectCfg, `- ansible.builtin.debug: {msg: ok}\n`),
				Check: resource.TestCheckResourceAttr("tulpar_ansible_project.acc", "files.roles/web/tasks/main.yml",
					"- ansible.builtin.debug: {msg: ok}\n")},
			{Config: `
resource "tulpar_ansible_project" "acc" {
  name  = "acc-base"
  files = { "site.yml" = "- hosts: all\n  tasks: []\n" }
}`, Check: func(_ *terraform.State) error {
				var got struct {
					Items []string `json:"items"`
				}
				testAccGet(t, "/cm/ansible/projects/acc-base/files", &got)
				if strings.Join(got.Items, " ") != "site.yml" {
					return fmt.Errorf("files: %v", got.Items)
				}
				return nil
			}},
		},
	})
}

const templateCfg = `
resource "tulpar_ansible_inventory" "acc" {
  name  = "acc-tpl"
  hosts = [{ name = "web01", address = "10.1.0.11" }]
}

resource "tulpar_ansible_project" "acc" {
  name = "acc-tpl"
}

resource "tulpar_ansible_template" "acc" {
  name      = "acc-nightly"
  project   = tulpar_ansible_project.acc.name
  playbook  = "site.yml"
  inventory = tulpar_ansible_inventory.acc.name
  tags      = ["web", "db"]
  forks     = %d
}

resource "tulpar_ansible_schedule" "acc" {
  name     = "acc-night"
  template = tulpar_ansible_template.acc.name
  cron     = "0 2 * * *"
}`

// TestAccAnsibleTemplateAndSchedule: a template of a project and an inventory (its tags a set: the site's «db,web»
// plans no change), changed in place, imported; a schedule of it, enabled by default.
func TestAccAnsibleTemplateAndSchedule(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccGone(t, "/cm/ansible/schedules/acc-night", "/cm/ansible/templates/acc-nightly",
			"/cm/ansible/projects/acc-tpl", "/cm/ansible/inventories/acc-tpl"),
		Steps: []resource.TestStep{
			{Config: fmt.Sprintf(templateCfg, 10), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ansible_template.acc", "tags.#", "2"),
				resource.TestCheckResourceAttr("tulpar_ansible_template.acc", "verbosity", "0"),
				resource.TestCheckResourceAttr("tulpar_ansible_schedule.acc", "enabled", "true"),
			)},
			{Config: fmt.Sprintf(templateCfg, 20), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_ansible_template.acc",
					plancheck.ResourceActionUpdate)}},
				Check: resource.TestCheckResourceAttr("tulpar_ansible_template.acc", "forks", "20")},
			{ResourceName: "tulpar_ansible_template.acc", ImportState: true, ImportStateId: "acc-nightly",
				ImportStateVerify: true},
		},
	})
}

// TestAccAnsibleImport: a definition made outside the configuration is not taken over — the site's «exists» names
// the import; imported, it plans no change.
func TestAccAnsibleImport(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/ansible/inventories/acc-outside"),
		Steps: []resource.TestStep{
			{PreConfig: func() {
				_, _ = testAccClient(t).Do(context.Background(), client.Request{Method: "DELETE",
					Path: "/cm/ansible/inventories/acc-outside"}) // a run before may have left it
				testAccCall(t, "PUT", "/cm/ansible/inventories/acc-outside", nil,
					map[string]any{"description": "made in the console", "existing": false})
			}, Config: `
resource "tulpar_ansible_inventory" "outside" {
  name = "acc-outside"
}`, ExpectError: regexpMust(`(?s)exists.*terraform import`)},
			{Config: `
import {
  to = tulpar_ansible_inventory.outside
  id = "acc-outside"
}

resource "tulpar_ansible_inventory" "outside" {
  name        = "acc-outside"
  description = "made in the console"
}`, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
				plancheck.ExpectEmptyPlan()}}},
		},
	})
}

// TestAccAnsibleCredentialImportKeepsItsKey: an SSH key pair the console made, imported with `generate_key = true`
// in its configuration, is kept — the import changes it in place, it does not make a new pair the hosts do not know.
func TestAccAnsibleCredentialImportKeepsItsKey(t *testing.T) {
	cfg := `
import {
  to = tulpar_ansible_credential.gen
  id = "acc-gen"
}

resource "tulpar_ansible_credential" "gen" {
  name         = "acc-gen"
  kind         = "ssh"
  user         = "deploy"
  generate_key = true
}`
	var key string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/ansible/credentials/acc-gen"),
		Steps: []resource.TestStep{
			{PreConfig: func() {
				_, _ = testAccClient(t).Do(context.Background(), client.Request{Method: "DELETE",
					Path: "/cm/ansible/credentials/acc-gen"}) // a run before may have left it
				testAccCall(t, "PUT", "/cm/ansible/credentials/acc-gen", nil,
					map[string]any{"kind": "ssh", "user": "deploy", "generate": true, "existing": false})
				var got map[string]any
				testAccGet(t, "/cm/ansible/credentials/acc-gen", &got)
				key, _ = got["public_key"].(string)
			}, Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("tulpar_ansible_credential.gen", plancheck.ResourceActionUpdate)}},
				Check: func(s *terraform.State) error {
					if got := attrOf(s, "tulpar_ansible_credential.gen", "public_key"); key == "" || got != key {
						return fmt.Errorf("the key pair changed: %q, was %q", got, key)
					}
					return nil
				}},
		},
	})
}
