// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// TestAccFirewallAlias: an alias changed between plan and apply is not overwritten; one that exists is imported, not
// taken over.
func TestAccFirewallAlias(t *testing.T) {
	cfg := func(cidr string) string {
		return fmt.Sprintf(`
resource "tulpar_firewall_alias" "a" {
  cluster = "c1"
  name    = "accal"
  cidr    = %q
  comment = "resolver"
}`, cidr)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("10.0.0.53"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_alias.a", "id", "c1/accal"),
				resource.TestCheckResourceAttr("tulpar_firewall_alias.a", "cidr", "10.0.0.53"),
			)},
			{ResourceName: "tulpar_firewall_alias.a", ImportState: true, ImportStateId: "c1/accal",
				ImportStateVerify: true},
			{Config: cfg("10.0.0.54"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "PUT", path: "/firewall/c1/aliases/accal",
						body: map[string]any{"cidr": "10.0.0.99", "comment": "resolver"}}}}},
			{Config: cfg("10.0.0.54"),
				Check: resource.TestCheckResourceAttr("tulpar_firewall_alias.a", "cidr", "10.0.0.54")},
			{ // deleted outside Terraform: made again
				PreConfig: func() { testAccCall(t, "DELETE", "/firewall/c1/aliases/accal", nil, nil) },
				Config:    cfg("10.0.0.54"),
				Check:     resource.TestCheckResourceAttr("tulpar_firewall_alias.a", "cidr", "10.0.0.54")},
			{
				PreConfig: func() {
					testAccCall(t, "PUT", "/firewall/c1/aliases/accdup", nil, map[string]any{"cidr": "10.0.0.7"})
					t.Cleanup(func() { testAccCall(t, "DELETE", "/firewall/c1/aliases/accdup", nil, nil) })
				},
				Config: cfg("10.0.0.54") + `
resource "tulpar_firewall_alias" "dup" {
  cluster = "c1"
  name    = "accdup"
  cidr    = "10.0.0.8"
}`,
				ExpectError: says("The alias exists"),
			},
		},
	})
}
