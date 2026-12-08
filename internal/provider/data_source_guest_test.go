// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDataSourceGuest: a guest by its number whatever its kind — a VM and a container; a number of no guest is an
// error.
func TestAccDataSourceGuest(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
data "tulpar_guest" "vm" {
  cluster = "c1"
  vmid    = 101
}
data "tulpar_guest" "ct" {
  cluster = "c1"
  vmid    = 103
}
data "tulpar_guest" "tpl" {
  cluster = "c1"
  vmid    = 9000
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.tulpar_guest.vm", "id", "c1/101"),
				resource.TestCheckResourceAttr("data.tulpar_guest.vm", "kind", "vm"),
				resource.TestCheckResourceAttr("data.tulpar_guest.vm", "name", "web1"),
				resource.TestCheckResourceAttr("data.tulpar_guest.vm", "node", "evi01"),
				resource.TestCheckResourceAttr("data.tulpar_guest.vm", "template", "false"),
				resource.TestCheckResourceAttr("data.tulpar_guest.ct", "kind", "container"),
				resource.TestCheckResourceAttr("data.tulpar_guest.ct", "name", "ct1"),
				resource.TestCheckResourceAttr("data.tulpar_guest.tpl", "template", "true"),
				resource.TestCheckResourceAttr("data.tulpar_guest.tpl", "status", "stopped"))},
			{Config: `
data "tulpar_guest" "none" {
  cluster = "c1"
  vmid    = 99999
}`, ExpectError: regexp.MustCompile(`(?i)not found|404|нет такой`)},
		},
	})
}

// TestAccStage8WithoutLicence: a site whose licence lacks the backups names the capability missing for a backup job;
// the guests' reads are there without it.
func TestAccStage8WithoutLicence(t *testing.T) {
	api := os.Getenv("TULPAR_NOSTAGE8_API")
	if api == "" {
		t.Skip("TULPAR_NOSTAGE8_API is not set (the fake site's port without EVI's backups)")
	}
	t.Setenv("TULPAR_API", api)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_backup_job" "j" {
  cluster  = "c1"
  schedule = "21:00"
  storage  = "local"
}`, PlanOnly: true, ExpectError: says("lacks evi.backup: it needs Tulpar 1.38.0 or later and the site licence's " +
				"function backup")},
			{Config: `
data "tulpar_guest" "vm" {
  cluster = "c1"
  vmid    = 101
}`, Check: resource.TestCheckResourceAttr("data.tulpar_guest.vm", "kind", "vm")},
		},
	})
}
