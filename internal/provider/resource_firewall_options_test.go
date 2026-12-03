// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// TestAccFirewallOptions: the options of a cluster, a node and a guest — each scope its own; a guest closed passes
// its «closed» itself.
func TestAccFirewallOptions(t *testing.T) {
	cfg := `
resource "tulpar_firewall_options" "c1" {
  scope     = "cluster"
  cluster   = "c1"
  enable    = true
  policy_in = "ACCEPT"
}
resource "tulpar_firewall_options" "node" {
  scope    = "node"
  node     = "evi01"
  enable   = true
  nosmurfs = true
}
resource "tulpar_firewall_options" "vm" {
  scope     = "vm"
  cluster   = "c1"
  vmid      = 101
  enable    = true
  dhcp      = true
  policy_in = "DROP"
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("Not an option of this scope"), Config: `
resource "tulpar_firewall_options" "x" {
  scope    = "vm"
  cluster  = "c1"
  vmid     = 101
  nosmurfs = true
}`},
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_options.c1", "enable", "true"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.c1", "policy_out", "ACCEPT"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.node", "nosmurfs", "true"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.node", "log_level_in", "nolog"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.vm", "dhcp", "true"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.vm", "policy_in", "DROP"),
				resource.TestCheckNoResourceAttr("tulpar_firewall_options.c1", "nosmurfs"),
				resource.TestCheckNoResourceAttr("tulpar_firewall_options.node", "policy_in"),
			)},
			{ResourceName: "tulpar_firewall_options.vm", ImportState: true, ImportStateId: "vm/c1/101",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_options.node", ImportState: true, ImportStateId: "node/evi01",
				ImportStateVerify: true},
		},
	})
}

// TestAccFirewallOptionsCloseCluster: closing a cluster passes its confirmation itself (the configuration is the
// confirmation) once the platform's group stands first; without it the error says how to put it there.
func TestAccFirewallOptionsCloseCluster(t *testing.T) {
	cfg := func(policy string) string {
		return fmt.Sprintf(`
resource "tulpar_firewall_rules" "c1" {
  scope    = "cluster"
  cluster  = "c1"
  platform = true
  rule     = [{ type = "in", action = "ACCEPT", proto = "tcp", dport = "443", comment = "https" }]
}
resource "tulpar_firewall_options" "c1" {
  scope      = "cluster"
  cluster    = "c1"
  enable     = true
  policy_in  = %q
  depends_on = [tulpar_firewall_rules.c1]
}`, policy)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: func() { testAccNoPlatform(t, "c1") }, Config: `
resource "tulpar_firewall_options" "c1" {
  scope     = "cluster"
  cluster   = "c1"
  enable    = true
  policy_in = "DROP"
}`, ExpectError: says("set platform = true on the cluster's tulpar_firewall_rules")},
			{Config: cfg("DROP"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "platform", "true"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.#", "1"),
				resource.TestCheckResourceAttr("tulpar_firewall_options.c1", "policy_in", "DROP"),
			)},
			{Config: cfg("ACCEPT"),
				Check: resource.TestCheckResourceAttr("tulpar_firewall_options.c1", "policy_in", "ACCEPT")},
		},
	})
}

// testAccNoPlatform takes the rule of the platform's group out of a cluster's rules (opening the cluster first): a
// test starts from a cluster without it, whatever the tests before it left.
func testAccNoPlatform(t *testing.T, cluster string) {
	t.Helper()
	testAccCall(t, "PUT", "/firewall/"+cluster+"/options", nil,
		map[string]any{"policy_in": "ACCEPT", "policy_out": "ACCEPT"})
	resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/firewall/" + cluster + "/rules"})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Platform bool `json:"platform"`
	}
	if err := resp.JSON(&got); err != nil {
		t.Fatal(err)
	}
	if got.Platform {
		testAccCall(t, "DELETE", "/firewall/"+cluster+"/rules/0", nil, nil)
	}
}
