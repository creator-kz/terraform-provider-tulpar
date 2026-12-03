// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func ipamCfg(description, owner string, snat bool) string {
	return fmt.Sprintf(`
resource "tulpar_ipam_pool" "p" {
  name        = "accpool"
  cidr        = "10.240.0.0/16"
  vni         = "31000-31099"
  description = %q
}
resource "tulpar_ipam_segment" "a" {
  segment = "accsega"
  pool    = tulpar_ipam_pool.p.name
  tenant  = "acct"
  owner   = %q
  snat    = %t
}
resource "tulpar_ipam_reservation" "db" {
  segment = tulpar_ipam_segment.a.segment
  ip      = cidrhost(tulpar_ipam_segment.a.cidr, 50)
  name    = "db1"
  mac     = "bc:24:11:aa:bb:cc"
}`, description, owner, snat)
}

// testAccVNetEverywhere checks through the API that a VNet is in every cluster, applied.
func testAccVNetEverywhere(t *testing.T, vnet string, clusters ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, c := range clusters {
			resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/sdn/" + c})
			if err != nil {
				return err
			}
			var st struct {
				VNets []map[string]any `json:"vnets"`
			}
			if err := resp.JSON(&st); err != nil {
				return err
			}
			found := false
			for _, v := range st.VNets {
				if v["vnet"] == vnet {
					found = true
					if v["pending_state"] != nil {
						return fmt.Errorf("the VNet %s of %s waits to be applied", vnet, c)
					}
				}
			}
			if !found {
				return fmt.Errorf("no VNet %s in %s", vnet, c)
			}
		}
		return testAccNothingPending(t, clusters[0])(s)
	}
}

// TestAccIPAM: a pool, a segment — its VNet in every cluster, applied — and a reservation; each changed, imported,
// planned empty after; a pool changed between plan and apply is not overwritten.
func TestAccIPAM(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/ipam/segments/accsega"),
		Steps: []resource.TestStep{
			{Config: ipamCfg("tenants", "team a", false), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ipam_pool.p", "prefix", "24"),
				resource.TestCheckResourceAttr("tulpar_ipam_segment.a", "cidr", "10.240.0.0/24"),
				resource.TestCheckResourceAttr("tulpar_ipam_segment.a", "gateway", "10.240.0.1"),
				resource.TestCheckResourceAttr("tulpar_ipam_segment.a", "prefix", "24"),
				resource.TestCheckResourceAttrSet("tulpar_ipam_segment.a", "vni"),
				resource.TestCheckResourceAttr("tulpar_ipam_reservation.db", "id", "accsega/10.240.0.50"),
				testAccVNetEverywhere(t, "accsega", "c1", "c2"),
			)},
			{ResourceName: "tulpar_ipam_pool.p", ImportState: true, ImportStateId: "accpool", ImportStateVerify: true},
			{ResourceName: "tulpar_ipam_segment.a", ImportState: true, ImportStateId: "accsega",
				ImportStateVerify: true},
			{ResourceName: "tulpar_ipam_reservation.db", ImportState: true, ImportStateId: "accsega/10.240.0.50",
				ImportStateVerify: true},
			{Config: ipamCfg("tenants of acc", "team b", true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ipam_pool.p", "description", "tenants of acc"),
				resource.TestCheckResourceAttr("tulpar_ipam_segment.a", "owner", "team b"),
				resource.TestCheckResourceAttr("tulpar_ipam_segment.a", "snat", "true"),
				testAccVNetEverywhere(t, "accsega", "c1", "c2"),
			)},
			{ // deleted outside Terraform: made again
				PreConfig: func() {
					testAccCall(t, "DELETE", "/ipam/segments/accsega/reservations/10.240.0.50", nil, nil)
				},
				Config: ipamCfg("tenants of acc", "team b", true),
				Check:  resource.TestCheckResourceAttr("tulpar_ipam_reservation.db", "name", "db1"),
			},
			{Config: ipamCfg("tenants again", "team b", true), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "PUT", path: "/ipam/pools/accpool", body: map[string]any{
						"cidr": "10.240.0.0/16", "vni": "31000-31099", "description": "by hand"}}}}},
			{Config: ipamCfg("tenants again", "team b", true),
				Check: resource.TestCheckResourceAttr("tulpar_ipam_pool.p", "description", "tenants again")},
		},
	})
}

// TestAccIPAMWithoutLicence: on a site whose licence lacks «ipam», a plan with an IPAM resource fails naming the
// capability; a resource that does not need it still plans and applies there.
func TestAccIPAMWithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOIPAM_API")
	if other == "" {
		t.Skip("TULPAR_NOIPAM_API: the fake site's second address (a licence without «ipam») is not set")
	}
	t.Setenv("TULPAR_API", other)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("lacks ipam: it needs Tulpar 1.31.0 or later and the site licence's function ipam"), Config: `
resource "tulpar_ipam_pool" "p" {
  name = "accnolic"
  cidr = "10.251.0.0/16"
  vni  = "32000-32099"
}`},
			{Config: `
resource "tulpar_tag" "t" {
  name  = "acc-nolic"
  color = "#123456"
}`, Check: resource.TestCheckResourceAttr("tulpar_tag.t", "id", "acc-nolic")},
		},
	})
}
