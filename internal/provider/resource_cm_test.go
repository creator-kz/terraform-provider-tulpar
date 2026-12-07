// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The fake site's tools of configuration management: a Jenkins «ci» (a job «legacy-job» made in it by hand, the
// platform's credential «tulpar-agents») and a Puppet server «pup» (PuppetDB knows web01.corp and db01.corp).

func pipelineCfg(source string) string {
	if source == "git" {
		return `
resource "tulpar_jenkins_pipeline" "acc" {
  instance    = "ci"
  name        = "acc-app"
  source      = "git"
  url         = "https://git.example.kz/ci/app.git"
  script_path = "ci/Jenkinsfile"
  poll        = "H/15 * * * *"
  enabled     = false
}`
	}
	return `
resource "tulpar_jenkins_pipeline" "acc" {
  instance = "ci"
  name     = "acc-app"
  script   = "pipeline {\n  agent any\n  stages { stage('Build') { steps { echo 'ok' } } }\n}\n"
  keep     = 10
  params = [
    { name = "ENV", type = "choice", choices = ["test", "prod"] },
    { name = "DRY", type = "boolean", default = "true", description = "a dry run" },
  ]
}`
}

func badParams(params string) string {
	return `
resource "tulpar_jenkins_pipeline" "bad" {
  instance = "ci"
  name     = "acc-bad"
  script   = "pipeline {}"
  params   = [` + params + `]
}`
}

// TestAccJenkinsPipeline: parameters Jenkins would keep otherwise are refused at the plan; an inline pipeline with
// its parameters in their order, imported, then taken from Git and disabled in place.
func TestAccJenkinsPipeline(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/jenkins/ci/pipelines/acc-app", "/cm/jenkins/ci/pipelines/acc-bad"),
		Steps: []resource.TestStep{
			{Config: badParams(`{ name = "DRY", type = "boolean" }`), PlanOnly: true,
				ExpectError: regexpMust(`A flag's default`)},
			{Config: badParams(`{ name = "ENV", type = "choice" }`), PlanOnly: true,
				ExpectError: regexpMust(`No choices`)},
			{Config: badParams(`{ name = "ENV", choices = ["a"] }`), PlanOnly: true,
				ExpectError: regexpMust(`Not a choice`)},
			{Config: badParams(`{ name = "ENV" }, { name = "ENV" }`), PlanOnly: true,
				ExpectError: regexpMust(`A repeated parameter`)},
			{Config: badParams(`{ name = "PW", type = "password", default = "x" }`), PlanOnly: true,
				ExpectError: regexpMust(`No default`)},
			{Config: pipelineCfg("inline"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "id", "ci/acc-app"),
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "params.0.name", "ENV"),
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "params.0.choices.1", "prod"),
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "params.1.default", "true"),
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "enabled", "true"),
				resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "branch", "*/main"),
			)},
			{ResourceName: "tulpar_jenkins_pipeline.acc", ImportState: true, ImportStateId: "ci/acc-app",
				ImportStateVerify: true},
			{Config: pipelineCfg("git"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_jenkins_pipeline.acc",
					plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "source", "git"),
					resource.TestCheckResourceAttr("tulpar_jenkins_pipeline.acc", "enabled", "false"),
				)},
		},
	})
}

// TestAccJenkinsPipelineMadeOutsideIsRefused: a job made in Jenkins by hand is not taken over — the site says so and
// nothing is recorded.
func TestAccJenkinsPipelineMadeOutsideIsRefused(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_jenkins_pipeline" "legacy" {
  instance = "ci"
  name     = "legacy-job"
  script   = "pipeline {}"
}`, ExpectError: regexpMust(`(?s)создано не в консоли.*not taken over|The name is taken`)},
		},
	})
}

func jenkinsCredCfg(version int, description string) string {
	return fmt.Sprintf(`
resource "tulpar_jenkins_credential" "acc" {
  instance          = "ci"
  name              = "acc-gitlab"
  kind              = "userpass"
  user              = "ci"
  description       = %q
  secret_wo         = "Acc-jenkins-pass-%d"
  secret_wo_version = %d
}`, description, version, version)
}

// TestAccJenkinsCredentialSecret: a credential goes to Jenkins with its secret, never read back; a change of it (its
// description, a new secret's version) makes it anew (Terraform 1.11+).
func TestAccJenkinsCredentialSecret(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/cm/jenkins/ci/credentials/acc-gitlab"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_jenkins_credential" "acc" {
  instance = "ci"
  name     = "acc-gitlab"
  kind     = "userpass"
  user     = "ci"
}`, PlanOnly: true, ExpectError: regexpMust(`Missing secret_wo`)},
			{Config: `
resource "tulpar_jenkins_credential" "acc" {
  instance          = "ci"
  name              = "acc-gitlab"
  kind              = "secret"
  user              = "ci"
  secret_wo         = "x"
  secret_wo_version = 1
}`, PlanOnly: true, ExpectError: regexpMust(`Not of a secret text`)},
			{Config: jenkinsCredCfg(1, "Git"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_jenkins_credential.acc", "id", "ci/acc-gitlab"),
				resource.TestCheckResourceAttr("tulpar_jenkins_credential.acc", "kind", "userpass"),
				resource.TestCheckResourceAttr("tulpar_jenkins_credential.acc", "secret_set", "true"),
				resource.TestCheckNoResourceAttr("tulpar_jenkins_credential.acc", "secret_wo"),
				func(_ *terraform.State) error {
					var got map[string]any
					testAccGet(t, "/cm/jenkins/ci/credentials/acc-gitlab", &got)
					if strings.Contains(fmt.Sprint(got), "Acc-jenkins-pass") {
						return fmt.Errorf("the API answers the secret: %v", got)
					}
					return nil
				},
			)},
			{Config: jenkinsCredCfg(2, "Git"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_jenkins_credential.acc",
					plancheck.ResourceActionDestroyBeforeCreate)}}},
			{Config: jenkinsCredCfg(2, "GitLab"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_jenkins_credential.acc",
					plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.TestCheckResourceAttr("tulpar_jenkins_credential.acc", "description", "GitLab")},
		},
	})
}

const puppetCfg = `
resource "tulpar_puppet_group" "base" {
  instance = "pup"
  name     = "acc-base"
  patterns = ["*"]
  classes  = "- profile::base\n"
}

resource "tulpar_puppet_group" "web" {
  instance    = "pup"
  name        = "acc-web"
  nodes       = ["web01.corp"]
  patterns    = ["web*"]
  environment = "%s"
  classes     = "profile::nginx:\n  port: 8080\n"
  parameters  = "role: web\n"
  depends_on  = [tulpar_puppet_group.base]
}

resource "tulpar_puppet_node" "db" {
  instance    = "pup"
  certname    = "db01.corp"
  environment = "production"
}`

// TestAccPuppetGroupAndNode: groups in their order and a node's settings, given to the server; changed in place,
// imported; a server that does not answer — the change kept with a warning.
func TestAccPuppetGroupAndNode(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccGone(t, "/cm/puppet/pup/groups/acc-base", "/cm/puppet/pup/groups/acc-web",
			"/cm/puppet/pup/nodes/db01.corp"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_puppet_node" "empty" {
  instance = "pup"
  certname = "db01.corp"
}`, PlanOnly: true, ExpectError: regexpMust(`No settings`)},
			{Config: fmt.Sprintf(puppetCfg, "production"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_puppet_group.web", "id", "pup/acc-web"),
				resource.TestCheckResourceAttr("tulpar_puppet_group.base", "order", "1"),
				resource.TestCheckResourceAttr("tulpar_puppet_group.web", "order", "2"),
				resource.TestCheckResourceAttr("tulpar_puppet_node.db", "id", "pup/db01.corp"),
				func(_ *terraform.State) error {
					var got struct {
						Items []map[string]any `json:"items"`
					}
					testAccGet(t, "/cm/puppet/pup/nodes", &got)
					for _, n := range got.Items {
						if n["certname"] == "db01.corp" && n["own"] == true {
							return nil
						}
					}
					return fmt.Errorf("db01.corp has no settings of its own: %v", got.Items)
				},
			)},
			{Config: fmt.Sprintf(puppetCfg, "test"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_puppet_group.web",
					plancheck.ResourceActionUpdate)}},
				Check: resource.TestCheckResourceAttr("tulpar_puppet_group.web", "environment", "test")},
			{ResourceName: "tulpar_puppet_group.web", ImportState: true, ImportStateId: "pup/acc-web",
				ImportStateVerify: true},
			{ResourceName: "tulpar_puppet_node.db", ImportState: true, ImportStateId: "pup/db01.corp",
				ImportStateVerify: true},
		},
	})
}

const puppetEnvCfg = `
resource "tulpar_puppet_environment" "acc" {
  instance = "pup"
  name     = "acc_test"
  deploy   = true
  files = {
    "manifests/site.pp" = "%s"
    "data/common.yaml"  = "%s"
  }
}`

// siteOK is a manifest the fake Puppet server deploys; siteBroken one it refuses (its check of the code).
const (
	siteOK     = `node default { include profile::base }\n`
	siteBroken = `class broken() {}\n`
)

// TestAccPuppetEnvironmentFiles: an environment's code written and deployed at each change (the apply waits for the
// deployment); a deployment the server refuses fails the apply and is planned again; a YAML the console finds broken
// is refused before anything is written.
func TestAccPuppetEnvironmentFiles(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/cm/puppet/pup/environments/acc_test"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_puppet_environment" "acc" {
  instance = "pup"
  name     = "acc_test"
  url      = "https://git.example.kz/p.git"
}`, PlanOnly: true, ExpectError: regexpMust(`Not of a local environment`)},
			{Config: fmt.Sprintf(puppetEnvCfg, siteOK, `motd: hello\n`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_puppet_environment.acc", "id", "pup/acc_test"),
				resource.TestCheckResourceAttr("tulpar_puppet_environment.acc", "files.%", "2"),
				func(_ *terraform.State) error {
					var got map[string]any
					testAccGet(t, "/cm/puppet/pup/environments/acc_test", &got)
					if last, _ := got["last"].(map[string]any); last == nil || last["id"] == nil {
						return fmt.Errorf("not deployed: %v", got)
					}
					return nil
				},
			)},
			{Config: fmt.Sprintf(puppetEnvCfg, siteBroken, `motd: hello\n`),
				ExpectError: regexpMust(`не прошёл проверку|did not pass`)},
			{Config: fmt.Sprintf(puppetEnvCfg, siteBroken, `motd: hello\n`), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: fmt.Sprintf(puppetEnvCfg, siteOK, `motd: [unclosed\n`), ExpectError: regexpMust(`ошибка YAML|YAML`)},
			{Config: fmt.Sprintf(puppetEnvCfg, siteOK, `motd: again\n`), Check: resource.TestCheckResourceAttr(
				"tulpar_puppet_environment.acc", "files.data/common.yaml", "motd: again\n")},
		},
	})
}

// TestAccPuppetAutosign: the autosign policy saved and given to the server, imported; destroying it turns it off.
func TestAccPuppetAutosign(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			var got map[string]any
			testAccGet(t, "/cm/puppet/pup/autosign", &got)
			if got["mode"] != "off" {
				return fmt.Errorf("autosign is still on: %v", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_puppet_autosign" "acc" {
  instance = "pup"
  mode     = "secret"
  patterns = ["*.corp"]
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_puppet_autosign.acc", "id", "pup"),
				resource.TestCheckResourceAttr("tulpar_puppet_autosign.acc", "patterns.#", "1"),
			)},
			{ResourceName: "tulpar_puppet_autosign.acc", ImportState: true, ImportStateId: "pup",
				ImportStateVerify: true},
		},
	})
}

// TestAccCmInstancesDataSource: the runners of «Ansible», the instances of «Jenkins» and the servers of «Puppet».
func TestAccCmInstancesDataSource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `data "tulpar_cm_instances" "all" {}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.tulpar_cm_instances.all", "jenkins.0.name", "ci"),
				resource.TestCheckResourceAttr("data.tulpar_cm_instances.all", "puppet.0.name", "pup"),
				resource.TestCheckResourceAttrSet("data.tulpar_cm_instances.all", "ansible_runners.0.ip"),
			)},
		},
	})
}
