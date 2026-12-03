// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The own backup's objects (Tulpar 1.32, the capability «backup»): the fake site has the component on, a dir
// repository «bk-dir» and the targets «s3-dr», «usb1» and «lib1» (a tape library).

func repoCfg(options, nodes string) string {
	return fmt.Sprintf(`
resource "tulpar_backup_repository" "nfs" {
  name    = "acc-nfs"
  type    = "nfs"
  server  = "10.0.0.9"
  export  = "/export/acc"
  options = %q
  %s
}
`, options, nodes)
}

// TestAccBackupRepository: an NFS repository made, read back, imported, changed, a change made in between refused,
// destroyed.
func TestAccBackupRepository(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/backup/repositories/acc-nfs"),
		Steps: []resource.TestStep{
			{Config: repoCfg("vers=4.2", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "id", "acc-nfs"),
				resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "export", "/export/acc"),
				resource.TestCheckNoResourceAttr("tulpar_backup_repository.nfs", "nodes"),
				resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "secret_set", "false"),
			)},
			{ResourceName: "tulpar_backup_repository.nfs", ImportState: true, ImportStateId: "acc-nfs",
				ImportStateVerify: true},
			{Config: repoCfg("vers=4.1", `nodes = ["evi01", "evi02"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "options", "vers=4.1"),
				resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "nodes.1", "evi02"),
			)},
			{Config: repoCfg("soft", `nodes = ["evi01", "evi02"]`), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/backup/repositories/acc-nfs", map[string]any{"type": "nfs", "server": "10.0.0.9",
						"export": "/export/acc", "options": "hard"}}}}},
			{Config: repoCfg("soft", `nodes = ["evi01", "evi02"]`),
				Check: resource.TestCheckResourceAttr("tulpar_backup_repository.nfs", "options", "soft")},
		},
	})
}

func targetCfg(prefix string, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_backup_target" "s3" {
  name       = "acc-s3"
  type       = "s3"
  node       = "evi01"
  endpoint   = "https://s3.example.kz"
  bucket     = "acc-bucket"
  access_key = "ACCKEY"
  path_style = true
  prefix     = %q
  %s
}
`, prefix, extra)
}

// TestAccBackupTarget: an S3 target made, read back, imported, changed, a change made in between refused; one a copy
// policy names is not destroyed — the API's words name the policy — and is once the policy is gone.
func TestAccBackupTarget(t *testing.T) {
	keep := `
resource "tulpar_backup_media_pool" "keep" {
  name   = "acc-keep"
  target = "lib1"
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/backup/targets/acc-s3", "/backup/media-pools/acc-keep"),
		Steps: []resource.TestStep{
			{Config: targetCfg("site/acc", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "id", "acc-s3"),
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "path_style", "true"),
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_set", "false"),
				resource.TestCheckNoResourceAttr("tulpar_backup_target.s3", "part_mib"),
			)},
			{ResourceName: "tulpar_backup_target.s3", ImportState: true, ImportStateId: "acc-s3",
				ImportStateVerify: true},
			{Config: targetCfg("site/acc2", "immutable_days = 7\n  part_mib = 16"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_backup_target.s3", "prefix", "site/acc2"),
					resource.TestCheckResourceAttr("tulpar_backup_target.s3", "immutable_days", "7"),
				)},
			{Config: targetCfg("site/acc3", "immutable_days = 7\n  part_mib = 16"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/backup/targets/acc-s3", map[string]any{"type": "s3", "node": "evi01",
						"endpoint": "https://s3.example.kz", "bucket": "acc-bucket", "access_key": "ACCKEY",
						"prefix": "by-hand"}}}}},
			{ // a copy policy names the target: its destroy is refused with the API's words
				PreConfig: func() {
					testAccCall(t, "PUT", "/backup/policies/acc-pol", nil, map[string]any{
						"from": []string{"bk-dir"}, "to": "acc-s3", "guests": map[string]any{"all": true},
						"schedule": "daily"})
				},
				Config: keep, ExpectError: says("acc-pol")},
			{
				PreConfig: func() { testAccCall(t, "DELETE", "/backup/policies/acc-pol", nil, nil) },
				Config:    keep,
				Check:     resource.TestCheckResourceAttr("tulpar_backup_media_pool.keep", "target", "lib1"),
			},
		},
	})
}

// TestAccBackupTargetSecret: an S3 target's secret key is write-only — written when made and when its version
// changes, never in the state (Terraform 1.11+, OpenTofu 1.11+).
func TestAccBackupTargetSecret(t *testing.T) {
	cfg := func(secret string, version int) string {
		return targetCfg("site/secret", fmt.Sprintf("secret_key_wo = %q\n  secret_key_wo_version = %d", secret, version))
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/backup/targets/acc-s3"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_backup_target" "usb" {
  name          = "acc-usb"
  type          = "usb"
  node          = "evi01"
  secret_key_wo = "nope"
}
`, PlanOnly: true, ExpectError: says("No secret for this type")}, // first: the destroy after the test plans the last
			{Config: cfg("Acc-S3-Secret-1", 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_set", "true"),
				resource.TestCheckNoResourceAttr("tulpar_backup_target.s3", "secret_key_wo"),
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_key_wo_version", "1"),
			)},
			{Config: cfg("Acc-S3-Secret-2", 2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_key_wo_version", "2"),
				resource.TestCheckNoResourceAttr("tulpar_backup_target.s3", "secret_key_wo"),
			)},
			// a change refused (made in between) in the apply of a new secret: nothing of it is recorded — the
			// version stays 2, so the next apply writes the secret
			{Config: targetCfg("site/moved", `secret_key_wo = "Acc-S3-Secret-3"
  secret_key_wo_version = 3`), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/backup/targets/acc-s3", map[string]any{"type": "s3", "node": "evi01",
						"endpoint": "https://s3.example.kz", "bucket": "acc-bucket", "access_key": "ACCKEY",
						"path_style": true, "prefix": "site/between"}}}}},
			{RefreshState: true, ExpectNonEmptyPlan: true, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_key_wo_version", "2"),
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "prefix", "site/between"),
			)},
			{Config: targetCfg("site/moved", `secret_key_wo = "Acc-S3-Secret-3"
  secret_key_wo_version = 3`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "secret_key_wo_version", "3"),
				resource.TestCheckResourceAttr("tulpar_backup_target.s3", "prefix", "site/moved"),
			)},
		},
	})
}

// TestAccBackupMediaPool: a media pool of the library «lib1» made, imported, changed, a change made in between
// refused, destroyed.
func TestAccBackupMediaPool(t *testing.T) {
	cfg := func(days int, set string) string {
		return fmt.Sprintf(`
resource "tulpar_backup_media_pool" "weekly" {
  name           = "acc-weekly"
  target         = "lib1"
  media_set      = %q
  retention_days = %d
  barcodes       = "W*L8"
}
`, set, days)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/backup/media-pools/acc-weekly"),
		Steps: []resource.TestStep{
			{Config: cfg(35, "week"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_media_pool.weekly", "retention_days", "35"),
				resource.TestCheckNoResourceAttr("tulpar_backup_media_pool.weekly", "offsite"),
			)},
			{ResourceName: "tulpar_backup_media_pool.weekly", ImportState: true, ImportStateId: "acc-weekly",
				ImportStateVerify: true},
			{Config: cfg(70, "month"),
				Check: resource.TestCheckResourceAttr("tulpar_backup_media_pool.weekly", "media_set", "month")},
			{Config: cfg(90, "month"), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/backup/media-pools/acc-weekly", map[string]any{"target": "lib1", "retention_days": 14}}}}},
			{Config: cfg(90, "month"),
				Check: resource.TestCheckResourceAttr("tulpar_backup_media_pool.weekly", "retention_days", "90")},
			{Config: `
resource "tulpar_backup_media_pool" "dup" {
  name   = "s3-dr"
  target = "lib1"
}
`, ExpectError: says("The name is taken")},
		},
	})
}

// TestAccBackupObjectOfTheSiteIsLeftAlone: a configuration naming a target the site already has (made outside it)
// fails with the import hint and records nothing — the configuration's next apply without it leaves the site's
// target where it was (a recorded, tainted one would be destroyed, and the site's target with it).
func TestAccBackupObjectOfTheSiteIsLeftAlone(t *testing.T) {
	there := func(*terraform.State) error {
		if _, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/backup/targets/acc-there"}); err != nil {
			return fmt.Errorf("the site's own target acc-there is gone: %v", err)
		}
		return nil
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: func() {
				testAccCall(t, "PUT", "/backup/targets/acc-there", nil, map[string]any{"type": "usb", "node": "evi01"})
				t.Cleanup(func() { // the site's target, whatever the test came to
					_, _, _ = testAccClient(t).Change(context.Background(), client.Request{Method: "DELETE",
						Path: "/backup/targets/acc-there"})
				})
			}, Config: `
resource "tulpar_backup_target" "there" {
  name = "acc-there"
  type = "usb"
  node = "evi01"
}
`, ExpectError: says("Import it")},
			{Config: "# the target is out of the configuration\n", Check: there},
		},
	})
}
