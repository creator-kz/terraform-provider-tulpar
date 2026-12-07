// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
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
