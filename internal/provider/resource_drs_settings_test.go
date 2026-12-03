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

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// drsDefaults: the fake site's DRS settings of c1 as it starts.
var drsDefaults = map[string]any{"enabled": true, "automation": "manual", "mode": "assigned", "threshold": 3,
	"interval_min": 5, "predictive": false, "allow_local_disks": false, "cpu_target_pct": 80, "mem_target_pct": 90,
	"concurrency": map[string]any{"cluster": 2, "node": 1}}

func drsSettingsCfg(automation string, threshold int, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_drs_settings" "c1" {
  cluster     = "c1"
  enabled     = true
  automation  = %q
  threshold   = %d
  concurrency = { cluster = 3, node = 2 }
  %s
}`, automation, threshold, extra)
}

// testAccDRSAutomation: the cluster's DRS automation as the API reads it.
func testAccDRSAutomation(t *testing.T, cluster, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/drs/" + cluster})
		if err != nil {
			return err
		}
		var st struct {
			Settings struct {
				Automation string `json:"automation"`
			} `json:"settings"`
		}
		if err := resp.JSON(&st); err != nil {
			return err
		}
		if st.Settings.Automation != want {
			return fmt.Errorf("DRS of %s: automation %q, not %q", cluster, st.Settings.Automation, want)
		}
		return nil
	}
}

// TestAccDRSSettings: a cluster's DRS settings set, imported, a change made in between refused, changed; destroying
// the resource leaves them as they are.
func TestAccDRSSettings(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Cleanup(func() {
				_, _, _ = testAccClient(t).Change(context.Background(), client.Request{Method: "PUT", Path: "/drs/c1/settings",
					Body: drsDefaults})
			})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccDRSAutomation(t, "c1", "full"),
		Steps: []resource.TestStep{
			{Config: drsSettingsCfg("partial", 2, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "id", "c1"),
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "interval_min", "5"),
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "concurrency.cluster", "3"),
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "mode", "assigned"),
				testAccDRSAutomation(t, "c1", "partial"),
			)},
			{ResourceName: "tulpar_drs_settings.c1", ImportState: true, ImportStateId: "c1", ImportStateVerify: true},
			{Config: drsSettingsCfg("partial", 4, ""), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/drs/c1/settings",
					map[string]any{"threshold": 5}}}}},
			{Config: drsSettingsCfg("full", 4, `mode = "used"
  predictive = true`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "threshold", "4"),
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "mode", "used"),
				resource.TestCheckResourceAttr("tulpar_drs_settings.c1", "predictive", "true"),
				testAccDRSAutomation(t, "c1", "full"),
			)},
		},
	})
}
