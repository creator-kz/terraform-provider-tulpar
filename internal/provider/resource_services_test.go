// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func serviceCfg(kind, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_service" "pg" {
  name = "acc-db"
  kind = %q
  %s
}`, kind, extra)
}

// TestAccService: an instance made (planned, pinned, deployed by its job), imported; another kind replaces it (an
// instance is not changed in place); a name the site has already is imported, not made; destroying it confirms the
// name and deletes its VMs.
func TestAccService(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/services/acc-db"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_service" "cache" {
  name = "cache"
  kind = "redis"
}`, ExpectError: regexpMust(`(?s)exists.*terraform import`)},
			{Config: serviceCfg("postgresql", `mode = "single"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_service.pg", "id", "acc-db"),
				resource.TestCheckResourceAttr("tulpar_service.pg", "mode", "single"),
				resource.TestCheckResourceAttrSet("tulpar_service.pg", "members"),
				resource.TestCheckResourceAttrSet("tulpar_service.pg", "size.cores"),
				resource.TestCheckResourceAttrSet("tulpar_service.pg", "ips.0"),
				resource.TestCheckResourceAttrSet("tulpar_service.pg", "vmids.0"),
				resource.TestCheckResourceAttrSet("tulpar_service.pg", "nodes.0"),
			)},
			{ResourceName: "tulpar_service.pg", ImportState: true, ImportStateId: "acc-db", ImportStateVerify: true},
			{Config: serviceCfg("mariadb", `mode = "single"`), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_service.pg",
					plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.TestCheckResourceAttr("tulpar_service.pg", "kind", "mariadb")},
		},
	})
}

// TestAccServicesData: the instances, the SAN's LUNs the nodes report and the tuning's rules, read.
func TestAccServicesData(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
data "tulpar_services" "all" {}

data "tulpar_san_luns" "free" {
  cluster = "c1"
  free    = true
}

data "tulpar_tuning_rules" "all" {}
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_services.all", "instances.*",
					map[string]string{"name": "cache", "kind": "redis", "mode": "single"}),
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_san_luns.free", "luns.*",
					map[string]string{"wwid": "3600a098038314f6b5d5d4f6c46705a99", "cluster": "c1", "in_seed": "false"}),
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_tuning_rules.all", "rules.*",
					map[string]string{"id": "TUN-NIC-RING"}),
			)},
		},
	})
}
