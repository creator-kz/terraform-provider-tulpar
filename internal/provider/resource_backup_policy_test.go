// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func policyCfg(schedule, keep, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_backup_target" "usb" {
  name = "acc-usb2"
  type = "usb"
  node = "evi01"
}
resource "tulpar_backup_policy" "p" {
  name     = "acc-to-usb"
  from     = ["bk-dir"]
  to       = tulpar_backup_target.usb.name
  guests   = { names = ["web1"], exclude = ["ct1"] }
  select   = "latest"
  schedule = %q
  keep     = { %s }
  %s
}
`, schedule, keep, extra)
}

// TestAccBackupPolicy: a copy policy to a USB set made with its target, read back, imported, changed (its schedule,
// its generations, switched off), a change made in between refused, a schedule the calendar refuses refused with the
// calendar's words before anything is written; destroyed with its target in order.
func TestAccBackupPolicy(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/backup/policies/acc-to-usb", "/backup/targets/acc-usb2"),
		Steps: []resource.TestStep{
			{Config: policyCfg("sun 03:00", "weekly = 4", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_policy.p", "id", "acc-to-usb"),
				resource.TestCheckResourceAttr("tulpar_backup_policy.p", "guests.names.0", "web1"),
				resource.TestCheckResourceAttr("tulpar_backup_policy.p", "keep.weekly", "4"),
				resource.TestCheckNoResourceAttr("tulpar_backup_policy.p", "keep.daily"),
				resource.TestCheckNoResourceAttr("tulpar_backup_policy.p", "enabled"),
			)},
			{ResourceName: "tulpar_backup_policy.p", ImportState: true, ImportStateId: "acc-to-usb",
				ImportStateVerify: true},
			{Config: policyCfg("daily", "daily = 7, weekly = 4", "enabled = false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_backup_policy.p", "schedule", "daily"),
					resource.TestCheckResourceAttr("tulpar_backup_policy.p", "keep.daily", "7"),
					resource.TestCheckResourceAttr("tulpar_backup_policy.p", "enabled", "false"),
				)},
			{Config: policyCfg("daily", "daily = 14", "enabled = false"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/backup/policies/acc-to-usb", map[string]any{"from": []string{"bk-dir"}, "to": "acc-usb2",
						"schedule": "weekly"}}}}},
			{Config: policyCfg("every day", "daily = 14", "enabled = false"), ExpectError: says("например")},
			{Config: policyCfg("daily", "daily = 14", "enabled = false"),
				Check: resource.TestCheckResourceAttr("tulpar_backup_policy.p", "keep.daily", "14")},
		},
	})
}

// TestAccBackupRestoreTest: a monthly restore test of the S3 target «s3-dr» made, imported, changed, destroyed.
func TestAccBackupRestoreTest(t *testing.T) {
	cfg := func(schedule, extra string) string {
		return fmt.Sprintf(`
resource "tulpar_backup_restore_test" "monthly" {
  name     = "acc-monthly"
  from     = "s3-dr"
  guests   = { random = 2 }
  schedule = %q
  storage  = "local-lvm"
  %s
}
`, schedule, extra)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/backup/restore-tests/acc-monthly"),
		Steps: []resource.TestStep{
			{Config: cfg("*-*-01 05:00", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_restore_test.monthly", "guests.random", "2"),
				resource.TestCheckResourceAttr("tulpar_backup_restore_test.monthly", "storage", "local-lvm"),
			)},
			{ResourceName: "tulpar_backup_restore_test.monthly", ImportState: true, ImportStateId: "acc-monthly",
				ImportStateVerify: true},
			{Config: cfg("*-*-15 05:00", "boot = true\n  node = \"evi01\""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_restore_test.monthly", "schedule", "*-*-15 05:00"),
				resource.TestCheckResourceAttr("tulpar_backup_restore_test.monthly", "boot", "true"),
			)},
		},
	})
}

// TestAccBackupCatalog: the catalog's copies (of a guest, of a target) and the runs as the API lists them — the fake
// site has a copy of web1 on «s3-dr» and its run.
func TestAccBackupCatalog(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
data "tulpar_backup_copies" "web1" {
  cluster = "c1"
  vmid    = "101"
}
data "tulpar_backup_copies" "none" {
  target = "usb1"
}
data "tulpar_backup_runs" "copies" {
  kind = "copy"
}
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.tulpar_backup_copies.web1", "copies.#", "1"),
				resource.TestCheckResourceAttr("data.tulpar_backup_copies.web1", "copies.0.guest", "web1"),
				resource.TestCheckResourceAttr("data.tulpar_backup_copies.web1", "copies.0.target", "s3-dr"),
				resource.TestCheckResourceAttrSet("data.tulpar_backup_copies.web1", "copies.0.id"),
				resource.TestCheckResourceAttr("data.tulpar_backup_copies.none", "copies.#", "0"),
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_backup_runs.copies", "runs.*",
					map[string]string{"id": "copy-1-fake", "state": "done", "ok": "1"}),
			)},
		},
	})
}

// TestAccBackupWithoutLicence: on a site whose licence lacks «backup», a plan with a backup resource fails naming the
// capability and the Tulpar and the licence's function that bring it; so does reading the catalog.
func TestAccBackupWithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOBACKUP_API")
	if other == "" {
		t.Skip("TULPAR_NOBACKUP_API: the fake site's second address (a licence without «backup») is not set")
	}
	t.Setenv("TULPAR_API", other)
	lacks := says("lacks backup: it needs Tulpar 1.32.0 or later and the site licence's function backup")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: lacks, Config: `
resource "tulpar_backup_media_pool" "p" {
  name   = "acc-nolic"
  target = "lib1"
}`},
			{ExpectError: lacks, Config: `
data "tulpar_backup_runs" "r" {}`},
		},
	})
}
