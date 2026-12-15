// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The fake site's Kubernetes cluster as it starts: the DevOps kit with 3 control planes and 3 workers.
var k8sFakeCluster = map[string]any{"control_planes": 3, "workers": 3}

func k8sClusterCfg(workers int, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_k8s_cluster" "k" {
  control_planes = 3
  workers        = %d
  %s
}`, workers, extra)
}

// testAccK8s: the cluster's state and workers as the API reads them (workers 0 — not checked).
func testAccK8s(t *testing.T, state string, workers int64) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			State  string `json:"state"`
			Params struct {
				Workers int64 `json:"workers"`
			} `json:"params"`
		}
		testAccGet(t, "/k8s/cluster", &got)
		if got.State != state || (workers != 0 && got.Params.Workers != workers) {
			return fmt.Errorf("the Kubernetes cluster: %s with %d workers, not %s with %d", got.State,
				got.Params.Workers, state, workers)
		}
		return nil
	}
}

// startedCheck starts the cluster's checks (a platform job of a few seconds on the fake site) after Terraform's plan
// and before its apply, without waiting for it: the apply meets «busy» and waits it out.
type startedCheck struct{ t *testing.T }

func (c startedCheck) CheckPlan(ctx context.Context, _ plancheck.CheckPlanRequest, _ *plancheck.CheckPlanResponse) {
	resp, err := testAccClient(c.t).Do(ctx, client.Request{Method: "POST", Path: "/k8s/check",
		Body: map[string]any{}})
	if err != nil || resp.Status != 202 {
		c.t.Fatalf("POST /k8s/check: %v", err)
	}
}

// TestAccK8sCluster: the cluster taken down, made by Terraform, imported, a change made in between refused, changed
// while another platform job runs (409 busy waited out); destroying it takes Kubernetes down, its VMs kept.
func TestAccK8sCluster(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccCall(t, "DELETE", "/k8s/cluster", url.Values{"mode": {"disable"}, "confirm": {"devops"}}, nil)
			t.Cleanup(func() { // the fake site's cluster again, for the tests after this one
				_, _, _ = testAccClient(t).Change(context.Background(), client.Request{Method: "PUT",
					Path: "/k8s/cluster", Body: k8sFakeCluster})
			})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccK8s(t, "disabled", 0),
		Steps: []resource.TestStep{
			{Config: k8sClusterCfg(2, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_cluster.k", "id", "cluster"),
				resource.TestCheckResourceAttr("tulpar_k8s_cluster.k", "state", "enabled"),
				resource.TestCheckResourceAttr("tulpar_k8s_cluster.k", "cilium_tunnel", "geneve"),
				resource.TestCheckResourceAttr("tulpar_k8s_cluster.k", "gitlab", "true"), // the site's default
				resource.TestCheckResourceAttrSet("tulpar_k8s_cluster.k", "worker_size.memory_mb"),
				resource.TestCheckResourceAttrSet("tulpar_k8s_cluster.k", "vms.0.name"),
				testAccK8s(t, "enabled", 2),
			)},
			{ResourceName: "tulpar_k8s_cluster.k", ImportState: true, ImportStateId: "cluster",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"destroy_mode"}},
			{Config: k8sClusterCfg(3, ""), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/k8s/cluster",
					map[string]any{"control_planes": 3, "workers": 1}}}}},
			{Config: k8sClusterCfg(3, `destroy_mode = "disable"`), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{startedCheck{t}}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_cluster.k", "workers", "3"),
					testAccK8s(t, "enabled", 3),
				)},
		},
	})
}

// TestAccK8sClusterExists: a deployed cluster is not made again — it is imported.
func TestAccK8sClusterExists(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: k8sClusterCfg(3, ""), ExpectError: regexpMust(`(?s)The Kubernetes cluster exists.*terraform import`)},
		},
	})
}

func k8sIngressCfg(replicas, path string) string {
	return fmt.Sprintf(`
resource "tulpar_k8s_ingress" "i" {
  replicas = %q
}

resource "tulpar_k8s_ingress_middleware" "ips" {
  name    = "acc-ips"
  type    = "ip_allow"
  sources = ["10.1.0.0/16"]
}

resource "tulpar_k8s_ingress_middleware" "hsts" {
  name        = "acc-hsts"
  type        = "headers"
  sts_seconds = 31536000
  frame_deny  = true
}

resource "tulpar_k8s_ingress_route" "acc" {
  name        = "acc"
  host        = "acc.corp.example.kz"
  path        = %q
  service     = { name = "acc", port = 8080 }
  middlewares = [tulpar_k8s_ingress_middleware.ips.name, tulpar_k8s_ingress_middleware.hsts.name]
}`, replicas, path)
}

func k8sBasicAuthCfg(version int) string {
	return fmt.Sprintf(`
resource "tulpar_k8s_ingress_middleware" "auth" {
  name             = "acc-auth"
  type             = "basic_auth"
  users_wo         = "ops:Acc-pass-%d"
  users_wo_version = %d
}

resource "tulpar_k8s_ingress_route" "auth" {
  name        = "acc-auth"
  host        = "auth.corp.example.kz"
  service     = { namespace = "tools", name = "auth", port = 80 }
  tls         = false
  middlewares = [tulpar_k8s_ingress_middleware.auth.name]
}`, version, version)
}

// testAccNoUsers: the middleware's users are never answered — users_set only.
func testAccNoUsers(t *testing.T, name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/k8s/ingress/middlewares/" + name})
		if err != nil {
			return err
		}
		var got map[string]any
		if err := resp.JSON(&got); err != nil {
			return err
		}
		if _, has := got["users"]; has || strings.Contains(string(resp.Body), "Acc-pass") || got["users_set"] != true {
			return fmt.Errorf("the middleware %s reads %s", name, resp.Body)
		}
		return nil
	}
}

// testAccReplicas: Traefik's replicas as the API reads them.
func testAccReplicas(t *testing.T, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			Replicas any `json:"replicas"`
		}
		testAccGet(t, "/k8s/ingress", &got)
		if fmt.Sprint(got.Replicas) != want {
			return fmt.Errorf("Traefik's replicas: %v, not %s", got.Replicas, want)
		}
		return nil
	}
}

// TestAccK8sIngress: Traefik's replicas, a route and two middlewares made, imported, a change made in between
// refused, changed; destroying them takes the route and the middlewares away and leaves the replicas to the site
// («auto»).
func TestAccK8sIngress(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccGone(t, "/k8s/ingress/routes/acc", "/k8s/ingress/middlewares/acc-ips",
				"/k8s/ingress/middlewares/acc-hsts"),
			testAccReplicas(t, "auto")),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_k8s_ingress_middleware" "bad" {
  name    = "acc-bad"
  type    = "ip_allow"
  sources = ["10.1.2.3/16"]
}`, PlanOnly: true, ExpectError: says("Write the network as its address")}, // first: the destroy plans the last
			{Config: k8sIngressCfg("2", "/"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress.i", "id", "ingress"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.acc", "service.namespace", "default"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.acc", "tls", "true"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.acc", "middlewares.#", "2"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_middleware.ips", "users_set", "false"),
				testAccReplicas(t, "2"),
			)},
			{ResourceName: "tulpar_k8s_ingress_route.acc", ImportState: true, ImportStateId: "acc",
				ImportStateVerify: true},
			{ResourceName: "tulpar_k8s_ingress_middleware.hsts", ImportState: true, ImportStateId: "acc-hsts",
				ImportStateVerify: true},
			{ResourceName: "tulpar_k8s_ingress.i", ImportState: true, ImportStateId: "ingress",
				ImportStateVerify: true},
			{Config: k8sIngressCfg("2", "/api"), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/k8s/ingress/routes/acc",
					map[string]any{"host": "outside.corp.example.kz", "service": map[string]any{"name": "acc",
						"port": 8080}, "middlewares": []string{"acc-ips", "acc-hsts"}}}}}},
			{Config: k8sIngressCfg("auto", "/api"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.acc", "host", "acc.corp.example.kz"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.acc", "path", "/api"),
				testAccReplicas(t, "auto"),
			)},
		},
	})
}

// TestAccK8sIngressBasicAuth: a basic-auth middleware's users are write-only — sent when it is made and when their
// version changes, never in the state nor in the API's answers (Terraform 1.11+, OpenTofu 1.11+).
func TestAccK8sIngressBasicAuth(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/k8s/ingress/routes/acc-auth", "/k8s/ingress/middlewares/acc-auth"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_k8s_ingress_middleware" "ips" {
  name     = "acc-ips2"
  type     = "ip_allow"
  sources  = ["10.1.0.0/16"]
  users_wo = "nope"
}
`, PlanOnly: true, ExpectError: says("No secret for this type")}, // first: the destroy after the test plans the last
			{Config: k8sBasicAuthCfg(1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_middleware.auth", "users_set", "true"),
				resource.TestCheckNoResourceAttr("tulpar_k8s_ingress_middleware.auth", "users_wo"),
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_route.auth", "tls", "false"),
				testAccNoUsers(t, "acc-auth"),
			)},
			{ResourceName: "tulpar_k8s_ingress_middleware.auth", ImportState: true, ImportStateId: "acc-auth",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"users_wo_version"}},
			{Config: k8sBasicAuthCfg(2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress_middleware.auth", "users_wo_version", "2"),
				testAccNoUsers(t, "acc-auth"),
			)},
		},
	})
}

// --- 1.1.0: the CI/CD settings (Tulpar 1.58.0), the Ingress address (Tulpar 1.57.0) ----------------------------------

func k8sCICfg(body string) string {
	return fmt.Sprintf("resource \"tulpar_k8s_ci\" \"c\" {\n%s\n}\n", body)
}

// testAccCI: the CI/CD settings as the API reads them (each value as fmt prints it: a list «[a b]»).
func testAccCI(t *testing.T, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got := map[string]any{}
		testAccGet(t, "/k8s/ci", &got)
		for k, v := range want {
			if fmt.Sprint(got[k]) != v {
				return fmt.Errorf("CI/CD's %s: %v, not %s", k, got[k], v)
			}
		}
		return nil
	}
}

// TestAccK8sCI: the CI/CD settings — only what the configuration names is sent, the rest read as it acts; imported;
// a change made in between refused; the tags and the registry changed; destroying the resource gives the site its
// defaults back. Wrong values are refused at plan, before the site is asked.
func TestAccK8sCI(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccCI(t, map[string]string{"runners": "1", "concurrent": "4", "tags": "[]",
			"registry": "auto", "run_untagged": "true"}),
		Steps: []resource.TestStep{
			{Config: k8sCICfg(`  tags = ["docker", "bad tag"]`), PlanOnly: true, ExpectError: says("Latin letters")},
			{Config: k8sCICfg(`  run_untagged = false`), PlanOnly: true, ExpectError: says("no tags")},
			{Config: k8sCICfg("  cpu_request_m = 500\n  cpu_limit_m = 400"), PlanOnly: true,
				ExpectError: says("below its request")},
			{Config: k8sCICfg(`  registry = "nexus"`), PlanOnly: true, ExpectError: says("auto")},
			{Config: k8sCICfg("  runners = 2\n  tags = [\"docker\", \"linux\"]"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "id", "ci"),
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "concurrent", "4"),
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "registry", "auto"),
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "registry_resolved", "harbor"),
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "enabled", "true"),
				resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "variables.#", "8"),
				testAccCI(t, map[string]string{"runners": "2", "tags": "[docker linux]"}),
			)},
			{ResourceName: "tulpar_k8s_ci.c", ImportState: true, ImportStateId: "ci", ImportStateVerify: true},
			{Config: k8sCICfg("  runners = 3\n  tags = [\"docker\", \"linux\"]"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t, "PUT", "/k8s/ci", map[string]any{"concurrent": 6}}}}},
			{Config: k8sCICfg("  runners = 2\n  tags = [\"docker\"]\n  registry = \"gitlab\""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "concurrent", "6"),
					resource.TestCheckResourceAttr("tulpar_k8s_ci.c", "registry_resolved", "gitlab"),
					testAccCI(t, map[string]string{"tags": "[docker]", "registry": "gitlab", "concurrent": "6"}),
				)},
		},
	})
}

// testAccAddress: the Ingress address as the API reads it.
func testAccAddress(t *testing.T, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			Address string `json:"address"`
		}
		testAccGet(t, "/k8s/ingress", &got)
		if got.Address != want {
			return fmt.Errorf("the Ingress address: %s, not %s", got.Address, want)
		}
		return nil
	}
}

func k8sAddressCfg(address string) string {
	return fmt.Sprintf("resource \"tulpar_k8s_ingress\" \"i\" {\n  replicas = \"auto\"\n  address  = %q\n}\n", address)
}

// TestAccK8sIngressAddress: the Ingress address over L2 and back through the balancer pair, imported; a value of
// neither is refused at plan; destroying the resource leaves the address (only the replicas go back to the site).
func TestAccK8sIngressAddress(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccAddress(t, "lb"),
		Steps: []resource.TestStep{
			{Config: k8sAddressCfg("bgp"), PlanOnly: true, ExpectError: says("lb or l2")},
			{Config: k8sAddressCfg("l2"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress.i", "address", "l2"), testAccAddress(t, "l2"))},
			{ResourceName: "tulpar_k8s_ingress.i", ImportState: true, ImportStateId: "ingress", ImportStateVerify: true},
			{Config: k8sAddressCfg("lb"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_k8s_ingress.i", "address", "lb"), testAccAddress(t, "lb"))},
		},
	})
}

// TestAccK8sCIWithoutLicence: on a site whose licence lacks «k8s», a plan with the CI/CD settings fails naming both
// capabilities and the Tulpar that brings the newer one.
func TestAccK8sCIWithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOK8S_API")
	if other == "" {
		t.Skip("TULPAR_NOK8S_API: the fake site's second address (a licence without «k8s») is not set")
	}
	t.Setenv("TULPAR_API", other)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: regexp.MustCompile(says("lacks k8s, k8s.ci: it needs Tulpar 1.58.0 or later and "+
				"the site licence's function k8s").String() + `(\s|$)`), // the function named once
				Config: k8sCICfg("  runners = 2")},
		},
	})
}

// --- 1.2.0: delivery through Argo CD (Tulpar 1.59.0) -------------------------------------------------------------

func k8sDeliveryCfg(body string) string {
	return fmt.Sprintf("resource \"tulpar_k8s_delivery\" \"d\" {\n%s\n}\n", body)
}

// testAccDelivery: Argo CD's settings as the API reads them (each value as fmt prints it: a list «[a b]»).
func testAccDelivery(t *testing.T, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got := map[string]any{}
		testAccGet(t, "/k8s/delivery", &got)
		for k, v := range want {
			if fmt.Sprint(got[k]) != v {
				return fmt.Errorf("Argo CD's %s: %v, not %s", k, got[k], v)
			}
		}
		return nil
	}
}

// TestAccK8sDelivery: Argo CD's settings — on or off and the administrators' AD groups; imported; a change made in
// between refused; destroying the resource gives the groups back and leaves the switch. A group with a comma is refused
// at plan.
func TestAccK8sDelivery(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccDelivery(t, map[string]string{"admin_groups": "[argocd-admins]", "enabled": "true"}),
		Steps: []resource.TestStep{
			{Config: k8sDeliveryCfg(`  admin_groups = ["ops,devs"]`), PlanOnly: true, ExpectError: says("letters")},
			{Config: k8sDeliveryCfg(`  admin_groups = ["argocd-admins", "Platform team"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "id", "delivery"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "enabled", "true"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "deployed", "true"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "ha", "true"),
					resource.TestCheckResourceAttrSet("tulpar_k8s_delivery.d", "url"),
					testAccDelivery(t, map[string]string{"admin_groups": "[argocd-admins Platform team]"}),
				)},
			{ResourceName: "tulpar_k8s_delivery.d", ImportState: true, ImportStateId: "delivery", ImportStateVerify: true},
			{Config: k8sDeliveryCfg(`  admin_groups = ["ops"]`), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t, "PUT", "/k8s/delivery", map[string]any{"admin_groups": []string{"argocd-admins"}}}}}},
			{Config: k8sDeliveryCfg("  enabled = false\n  admin_groups = [\"ops\"]"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "enabled", "false"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery.d", "deployed", "false"),
					testAccDelivery(t, map[string]string{"enabled": "false", "admin_groups": "[ops]"}),
				)},
			// on again: the next tests find Argo CD as the fake site has it
			{Config: k8sDeliveryCfg("  enabled = true\n  admin_groups = [\"ops\"]"),
				Check: testAccDelivery(t, map[string]string{"enabled": "true"})},
		},
	})
}

func k8sProjectCfg(body string) string {
	return fmt.Sprintf("resource \"tulpar_k8s_delivery_project\" \"p\" {\n  name = \"acc-shop\"\n%s\n}\n", body)
}

const k8sProjectBase = "  repositories = [\"team/shop\", \"team/shop-api\"]\n  namespaces = [\"acc-shop\"]\n"

// testAccProject: a delivery project as the API reads it; nil — it must not be there.
func testAccProject(t *testing.T, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got := map[string]any{}
		status := testAccGetStatus(t, "/k8s/delivery/projects/acc-shop", &got)
		if want == nil {
			if status != 404 {
				return fmt.Errorf("the delivery project acc-shop is still there (%d)", status)
			}
			return nil
		}
		for k, v := range want {
			if fmt.Sprint(got[k]) != v {
				return fmt.Errorf("the project's %s: %v, not %s", k, got[k], v)
			}
		}
		return nil
	}
}

// TestAccK8sDeliveryProject: a delivery project made, its windows changed, imported by its name and deleted; what the
// site would refuse is refused at plan — a reserved name, a namespace of the platform, a repository with «.git», a
// window's schedule that is not cron.
func TestAccK8sDeliveryProject(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccProject(t, nil),
		Steps: []resource.TestStep{
			{Config: strings.Replace(k8sProjectCfg(k8sProjectBase), `"acc-shop"`, `"default"`, 1), PlanOnly: true,
				ExpectError: says("taken")},
			{Config: k8sProjectCfg("  repositories = [\"team/shop\"]\n  namespaces = [\"kube-system\"]"), PlanOnly: true,
				ExpectError: says("platform")},
			{Config: k8sProjectCfg("  repositories = [\"team/shop.git\"]\n  namespaces = [\"acc-shop\"]"), PlanOnly: true,
				ExpectError: says(".git")},
			{Config: k8sProjectCfg(k8sProjectBase + "  windows = [{ kind = \"deny\", schedule = \"nightly\", duration = \"1h\" }]"),
				PlanOnly: true, ExpectError: says("cron")},
			{Config: k8sProjectCfg(k8sProjectBase + "  sync = \"manual\"\n  groups = [\"Shop devs\"]\n" +
				"  windows = [{ kind = \"deny\", schedule = \"0 22 * * 5\", duration = \"60h\" }]"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "sync", "manual"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "self_heal", "true"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "prune", "false"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "windows.0.manual_sync", "false"),
					testAccProject(t, map[string]string{"sync": "manual", "groups": "[Shop devs]",
						"repositories": "[team/shop team/shop-api]"}),
				)},
			{ResourceName: "tulpar_k8s_delivery_project.p", ImportState: true, ImportStateId: "acc-shop",
				ImportStateVerify: true},
			{Config: k8sProjectCfg(k8sProjectBase + "  windows = [\n    { kind = \"deny\", schedule = \"0 22 * * 5\", " +
				"duration = \"60h\" },\n    { kind = \"allow\", schedule = \"0 9 * * 1-5\", duration = \"8h\", " +
				"manual_sync = true },\n  ]"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "sync", "auto"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "windows.#", "2"),
					resource.TestCheckResourceAttr("tulpar_k8s_delivery_project.p", "groups.#", "0"),
					testAccProject(t, map[string]string{"sync": "auto", "groups": "[]"}),
				)},
		},
	})
}

// TestAccK8sDeliveryWithoutLicence: on a site whose licence lacks «k8s», a plan with a delivery project fails naming
// the capabilities and the Tulpar that brings the newer one.
func TestAccK8sDeliveryWithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOK8S_API")
	if other == "" {
		t.Skip("TULPAR_NOK8S_API: the fake site's second address (a licence without «k8s») is not set")
	}
	t.Setenv("TULPAR_API", other)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("k8s.delivery: it needs Tulpar 1.59.0 or later"),
				Config: k8sProjectCfg(k8sProjectBase)},
			{PlanOnly: true, ExpectError: says("k8s.delivery: it needs Tulpar 1.59.0 or later"),
				Config: k8sDeliveryCfg("  enabled = true")},
		},
	})
}
