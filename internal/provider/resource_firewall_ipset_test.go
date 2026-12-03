// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// TestAccFirewallIPSetEntries: a set's entries are the configuration's (changed one by one); a set changed between
// plan and apply is not overwritten; with the entries left out, they are not managed.
func TestAccFirewallIPSetEntries(t *testing.T) {
	cfg := func(comment, entries string) string {
		return `
resource "tulpar_firewall_ipset" "admins" {
  scope   = "cluster"
  cluster = "c1"
  name    = "accadmins"
  comment = "` + comment + `"` + entries + `
}
resource "tulpar_firewall_ipset" "filter" {
  scope   = "vm"
  cluster = "c1"
  vmid    = 101
  name    = "ipfilter-net0"
  entry   = [{ cidr = "10.10.0.5" }]
}`
	}
	first := `
  entry   = [{ cidr = "10.9.0.0/24" }, { cidr = "10.9.1.5", comment = "jump" }]`
	second := `
  entry   = [{ cidr = "10.9.1.5", comment = "jump" }, { cidr = "10.9.2.0/24", nomatch = true }]`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/firewall/c1/ipsets/accadmins", "/vms/c1/101/firewall/ipsets/ipfilter-net0"),
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("false is the same as leaving it out"),
				Config: cfg("admins", `
  entry   = [{ cidr = "10.9.1.5", nomatch = false }]`)},
			{Config: cfg("admins", first), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "id", "cluster/c1/accadmins"),
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "entry.#", "2"),
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.filter", "id", "vm/c1/101/ipfilter-net0"),
			)},
			{ResourceName: "tulpar_firewall_ipset.admins", ImportState: true, ImportStateId: "cluster/c1/accadmins",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_ipset.filter", ImportState: true,
				ImportStateId: "vm/c1/101/ipfilter-net0", ImportStateVerify: true},
			{Config: cfg("admins", second), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "entry.#", "2"),
				resource.TestCheckTypeSetElemNestedAttrs("tulpar_firewall_ipset.admins", "entry.*",
					map[string]string{"cidr": "10.9.2.0/24", "nomatch": "true"}),
				resource.TestCheckTypeSetElemNestedAttrs("tulpar_firewall_ipset.admins", "entry.*",
					map[string]string{"cidr": "10.9.1.5", "comment": "jump"}),
			)},
			{Config: cfg("admins of c1", second), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "POST", path: "/firewall/c1/ipsets/accadmins/entries",
						body: map[string]any{"cidr": "10.9.9.9"}}}}},
			{Config: cfg("admins of c1", second), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "comment", "admins of c1"),
				resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "entry.#", "2"),
			)},
			{Config: cfg("admins of c1", ""), PlanOnly: true}, // entries left out: no change
			{ // deleted outside Terraform: made again with its entries
				PreConfig: func() { testAccCall(t, "DELETE", "/firewall/c1/ipsets/accadmins", nil, nil) },
				Config:    cfg("admins of c1", second),
				Check:     resource.TestCheckResourceAttr("tulpar_firewall_ipset.admins", "entry.#", "2")},
		},
	})
}
