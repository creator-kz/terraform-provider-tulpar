// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func backupJobCfg(vmids, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_backup_job" "j" {
  cluster   = "c1"
  schedule  = "21:00"
  storage   = "local"
  vmids     = [%s]
  keep_last = 3
  comment   = "by terraform"
  %s
}`, vmids, extra)
}

// testAccBackupJobSays reads the job as the site keeps it and checks it.
func testAccBackupJobSays(t *testing.T, id *string, check func(got map[string]any) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources["tulpar_backup_job.j"]
		if !ok {
			return fmt.Errorf("no tulpar_backup_job.j in the state")
		}
		*id = rs.Primary.ID
		var got map[string]any
		testAccGet(t, "/backup-jobs/"+*id, &got)
		return check(got)
	}
}

// TestAccBackupJob: a job of EVI made (the site names it), its guests and mode changed, imported, a change made behind
// Terraform's back put right by the next apply, deleted with destroy.
func TestAccBackupJob(t *testing.T) {
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			return testAccGone(t, "/backup-jobs/"+id)(nil)
		},
		Steps: []resource.TestStep{
			{Config: backupJobCfg("101", `exclude = [103]`), PlanOnly: true,
				ExpectError: regexp.MustCompile(`exclude goes with every guest`)},
			{Config: backupJobCfg("101", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr("tulpar_backup_job.j", "id", regexp.MustCompile(`^c1/backup-[0-9a-f]{12}$`)),
				resource.TestCheckResourceAttr("tulpar_backup_job.j", "mode", "snapshot"),
				resource.TestCheckResourceAttr("tulpar_backup_job.j", "enabled", "true"),
				resource.TestCheckResourceAttr("tulpar_backup_job.j", "exclude.#", "0"),
				testAccBackupJobSays(t, &id, func(got map[string]any) error {
					if got["vmid"] != "101" || got["prune-backups"] != "keep-last=3" || fmt.Sprint(got["all"]) != "0" {
						return fmt.Errorf("the job on the site: %v", got)
					}
					return nil
				}))},
			{Config: backupJobCfg("101, 104", `mode = "suspend"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_backup_job.j", "vmids.#", "2"),
				testAccBackupJobSays(t, &id, func(got map[string]any) error {
					if got["vmid"] != "101,104" || got["mode"] != "suspend" {
						return fmt.Errorf("the job on the site: %v", got)
					}
					return nil
				}))},
			{ResourceName: "tulpar_backup_job.j", ImportState: true, ImportStateVerify: true},
			{PreConfig: func() {
				testAccCall(t, "PUT", "/backup-jobs/"+id, nil, map[string]any{"schedule": "sun 03:00",
					"storage": "local", "selection": "all", "vmids": []int{}})
			}, Config: backupJobCfg("101, 104", `mode = "suspend"`), Check: testAccBackupJobSays(t, &id,
				func(got map[string]any) error {
					if got["schedule"] != "21:00" || got["vmid"] != "101,104" || fmt.Sprint(got["all"]) != "0" {
						return fmt.Errorf("the change behind Terraform's back stayed: %v", got)
					}
					return nil
				})},
			{Config: backupJobCfg("", `exclude = [103]`), Check: testAccBackupJobSays(t, &id,
				func(got map[string]any) error {
					if fmt.Sprint(got["all"]) != "1" || got["exclude"] != "103" || got["vmid"] != nil {
						return fmt.Errorf("every guest but 103: %v", got)
					}
					return nil
				})},
		},
	})
}

// TestAccBackupJobOnPbsRetentionRefused: PBS keeps its own retention — a job to a PBS storage with keep_* is refused
// with the site's words, nothing made.
func TestAccBackupJobOnPbsRetentionRefused(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_backup_job" "j" {
  cluster   = "c1"
  schedule  = "21:00"
  storage   = "pbs1"
  keep_last = 3
}`, ExpectError: regexp.MustCompile(`PBS`)},
			{Config: `
resource "tulpar_backup_job" "j" {
  cluster  = "c1"
  job_id   = "backup-iac-pbs"
  schedule = "sun 01:00"
  storage  = "pbs1"
}`, Check: resource.TestCheckResourceAttr("tulpar_backup_job.j", "id", "c1/backup-iac-pbs")},
		},
	})
}
