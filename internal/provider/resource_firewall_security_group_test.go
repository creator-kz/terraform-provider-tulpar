// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// TestAccFirewallSecurityGroup: a group with its rules; a group changed between plan and apply is not overwritten;
// renamed, it is replaced with its rules (emptied and deleted first).
func TestAccFirewallSecurityGroup(t *testing.T) {
	cfg := func(name, comment string) string {
		return fmt.Sprintf(`
resource "tulpar_firewall_security_group" "g" {
  cluster = "c1"
  name    = %q
  comment = %q
}
resource "tulpar_firewall_rules" "g" {
  scope   = "group"
  cluster = "c1"
  group   = tulpar_firewall_security_group.g.name
  rule    = [{ type = "in", action = "ACCEPT", proto = "tcp", dport = "5432" }]
}`, name, comment)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/firewall/c1/groups/accsg", "/firewall/c1/groups/accsg2"),
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("must be 2–18 characters"), Config: `
resource "tulpar_firewall_security_group" "x" {
  cluster = "c1"
  name    = "a-name-longer-than-eighteen"
}`},
			{Config: cfg("accsg", "db"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_security_group.g", "id", "c1/accsg"),
				resource.TestCheckResourceAttr("tulpar_firewall_security_group.g", "comment", "db"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.g", "id", "group/c1/accsg"),
			)},
			{ResourceName: "tulpar_firewall_security_group.g", ImportState: true, ImportStateId: "c1/accsg",
				ImportStateVerify: true},
			{Config: cfg("accsg", "databases"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "PUT", path: "/firewall/c1/groups/accsg",
						body: map[string]any{"comment": "by hand"}}}}},
			{Config: cfg("accsg", "databases"),
				Check: resource.TestCheckResourceAttr("tulpar_firewall_security_group.g", "comment", "databases")},
			{ // deleted outside Terraform (its rules first): made again with its rules
				PreConfig: func() {
					testAccCall(t, "PUT", "/firewall/c1/groups/accsg/rules", nil, map[string]any{"rules": []any{}})
					testAccCall(t, "DELETE", "/firewall/c1/groups/accsg", nil, nil)
				},
				Config: cfg("accsg", "databases"),
				Check:  resource.TestCheckResourceAttr("tulpar_firewall_rules.g", "rule.#", "1")},
			{Config: cfg("accsg2", "databases"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_firewall_security_group.g", plancheck.ResourceActionReplace),
					plancheck.ExpectResourceAction("tulpar_firewall_rules.g", plancheck.ResourceActionReplace)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_firewall_security_group.g", "id", "c1/accsg2"),
					resource.TestCheckResourceAttr("tulpar_firewall_rules.g", "rule.#", "1"),
					testAccGone(t, "/firewall/c1/groups/accsg"),
				)},
		},
	})
}
