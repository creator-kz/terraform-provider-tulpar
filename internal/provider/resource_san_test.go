// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The fake site's reference lab: an empty LUN that evi01 and evi02 of c1 see.
const sanFreeLUN = "3600a098038314f6b5d5d4f6c46705a99"

func sanLunCfg(alias string) string {
	return fmt.Sprintf(`
resource "tulpar_san_lun" "acc" {
  wwid       = %q
  cluster    = "c1"
  alias      = %q
  vg         = "vg_acc"
  storage_id = "acc-san"
  nodes      = ["evi02", "evi01"]
  content    = ["rootdir", "images"]
  create     = true
}`, sanFreeLUN, alias)
}

// TestAccSanLun: an empty LUN attached as shared LVM storage (its volume group made), imported; another alias replaces
// it (a LUN is not changed in place); destroying it removes it from the seed only — the storage stays.
func TestAccSanLun(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/san/luns/"+sanFreeLUN),
		Steps: []resource.TestStep{
			{Config: sanLunCfg("acc-lun"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_san_lun.acc", "id", sanFreeLUN),
				resource.TestCheckResourceAttr("tulpar_san_lun.acc", "nodes.#", "2"),
				resource.TestCheckResourceAttr("tulpar_san_lun.acc", "snapshot", "false"),
			)},
			{ResourceName: "tulpar_san_lun.acc", ImportState: true, ImportStateId: sanFreeLUN, ImportStateVerify: true},
			{Config: sanLunCfg("acc-lun2"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_san_lun.acc",
					plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.TestCheckResourceAttr("tulpar_san_lun.acc", "alias", "acc-lun2")},
		},
	})
}

func sanTargetCfg(portals, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_san_iscsi_target" "acc" {
  key     = "iqn.2026-12.kz.tulpar:acc.t1"
  portals = %s
  nodes   = ["evi06", "evi05"]
  %s
}`, portals, extra)
}

// TestAccSanIscsiTarget: an iSCSI target made, imported, a change made in between refused, changed whole; a portal
// written otherwise than the site keeps it refused at plan; destroying it removes it from the seed only.
func TestAccSanIscsiTarget(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/san/iscsi-targets/iqn.2026-12.kz.tulpar:acc.t1"),
		Steps: []resource.TestStep{
			{Config: sanTargetCfg(`["10.50.0.20:3260"]`, ""), PlanOnly: true,
				ExpectError: says("Write the portal as the site keeps it")}, // first: the destroy plans the last
			{Config: sanTargetCfg(`["10.50.0.20"]`, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc", "id", "iqn.2026-12.kz.tulpar:acc.t1"),
				resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc", "password_set", "false"),
				resource.TestCheckNoResourceAttr("tulpar_san_iscsi_target.acc", "chap_user"),
			)},
			{ResourceName: "tulpar_san_iscsi_target.acc", ImportState: true,
				ImportStateId: "iqn.2026-12.kz.tulpar:acc.t1", ImportStateVerify: true},
			{Config: sanTargetCfg(`["10.50.0.20", "10.51.0.20"]`, ""), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/san/iscsi-targets/iqn.2026-12.kz.tulpar:acc.t1",
					map[string]any{"portals": []string{"10.50.0.21"}, "nodes": []string{"evi05", "evi06"}}}}}},
			{Config: sanTargetCfg(`["10.50.0.20", "10.51.0.20:3261"]`, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc", "portals.1", "10.51.0.20:3261"),
			)},
		},
	})
}

// TestAccSanIscsiTargetChap: a target's CHAP password is write-only — written when made and when its version
// changes, never in the state nor in the API's answers (Terraform 1.11+, OpenTofu 1.11+).
func TestAccSanIscsiTargetChap(t *testing.T) {
	chap := func(version int) string {
		return sanTargetCfg(`["10.50.0.30"]`, fmt.Sprintf(`chap_user = "acc"
  chap_secret = "acc_chap"
  chap_password_wo = "Acc-chap-pass-%d"
  chap_password_wo_version = %d`, version, version))
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/san/iscsi-targets/iqn.2026-12.kz.tulpar:acc.t1"),
		Steps: []resource.TestStep{
			{Config: chap(1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc", "password_set", "true"),
				resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc", "chap_secret", "acc_chap"),
				resource.TestCheckNoResourceAttr("tulpar_san_iscsi_target.acc", "chap_password_wo"),
			)},
			{ResourceName: "tulpar_san_iscsi_target.acc", ImportState: true,
				ImportStateId: "iqn.2026-12.kz.tulpar:acc.t1", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"chap_password_wo_version"}},
			{Config: chap(2), Check: resource.TestCheckResourceAttr("tulpar_san_iscsi_target.acc",
				"chap_password_wo_version", "2")},
		},
	})
}
