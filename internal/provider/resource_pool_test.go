// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"net/url"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const poolV1 = `
resource "tulpar_pool" "p" {
  cluster = "c1"
  name    = "acc-pool"
  title   = "Acceptance"
  quota   = { vcpus = 8 }
}
resource "tulpar_pool" "child" {
  cluster = "c1"
  name    = "${tulpar_pool.p.name}/web"
}
`

const poolV2 = `
resource "tulpar_pool" "p" {
  cluster   = "c1"
  name      = "acc-pool"
  title     = "Acceptance 2"
  priority  = "high"
  quota     = { vcpus = 16, guests = 10 }
  alert_pct = 80
}
resource "tulpar_pool" "child" {
  cluster  = "c1"
  name     = "${tulpar_pool.p.name}/web"
  priority = "250"
}
`

func TestAccPool(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, poolPath("c1", "acc-pool"), poolPath("c1", "acc-pool/web")),
		Steps: []resource.TestStep{
			{Config: poolV1, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_pool.p", "id", "c1/acc-pool"),
				resource.TestCheckResourceAttr("tulpar_pool.p", "quota.vcpus", "8"),
				resource.TestCheckNoResourceAttr("tulpar_pool.p", "quota.guests"),
				resource.TestCheckResourceAttr("tulpar_pool.p", "alert_pct", "90"),
				resource.TestCheckResourceAttr("tulpar_pool.child", "id", "c1/acc-pool/web"),
			)},
			{ResourceName: "tulpar_pool.p", ImportState: true, ImportStateId: "c1/acc-pool", ImportStateVerify: true},
			{ResourceName: "tulpar_pool.child", ImportState: true, ImportStateId: "c1/acc-pool/web",
				ImportStateVerify: true},
			{Config: poolV2, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_pool.p", "title", "Acceptance 2"),
				resource.TestCheckResourceAttr("tulpar_pool.p", "priority", "high"),
				resource.TestCheckResourceAttr("tulpar_pool.p", "quota.guests", "10"),
				resource.TestCheckResourceAttr("tulpar_pool.child", "priority", "250"),
			)},
			{ // the pool deleted in the console: the next plan creates it again
				PreConfig: func() {
					testAccCall(t, "DELETE", poolPath("c1", "acc-pool/web"), url.Values{"confirm": {"acc-pool/web"}}, nil)
				},
				Config: poolV2,
				Check:  resource.TestCheckResourceAttr("tulpar_pool.child", "priority", "250"),
			},
		},
	})
}
