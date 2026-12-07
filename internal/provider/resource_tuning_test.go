// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func tuningCfg(profile, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_node_tuning" "t" {
  profile = %q
  %s
}`, profile, extra)
}

// testAccTuning: the site's tuning as the API reads it — «profile enable/disable», the lists sorted and joined.
func testAccTuning(t *testing.T, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			Profile string   `json:"profile"`
			Enable  []string `json:"enable"`
			Disable []string `json:"disable"`
		}
		testAccGet(t, "/tuning", &got)
		sort.Strings(got.Enable)
		sort.Strings(got.Disable)
		if s := got.Profile + " " + strings.Join(got.Enable, ",") + "/" + strings.Join(got.Disable, ","); s != want {
			return fmt.Errorf("the node tuning: %q, not %q", s, want)
		}
		return nil
	}
}

// TestAccNodeTuning: the profile and the explicit rules set, imported, a change made in between refused, changed;
// destroying the resource leaves the site's tuning as it is.
func TestAccNodeTuning(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Cleanup(func() {
				_, _, _ = testAccClient(t).Change(context.Background(), client.Request{Method: "PUT", Path: "/tuning",
					Body: map[string]any{"profile": "balanced"}})
			})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccTuning(t, "performance TUN-CPU-PERF,TUN-NIC-RING/TUN-SWAP"),
		Steps: []resource.TestStep{
			{Config: tuningCfg("performance", `enable = ["TUN-NIC-RING"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_node_tuning.t", "id", "tuning"),
				resource.TestCheckResourceAttr("tulpar_node_tuning.t", "disable.#", "0"),
				testAccTuning(t, "performance TUN-NIC-RING/"),
			)},
			{ResourceName: "tulpar_node_tuning.t", ImportState: true, ImportStateId: "tuning", ImportStateVerify: true},
			{Config: tuningCfg("performance", `enable = ["TUN-NIC-RING"]
  disable = ["TUN-SWAP"]`), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/tuning",
					map[string]any{"profile": "keep", "enable": []string{"TUN-NIC-RING"}}}}}},
			{Config: tuningCfg("performance", `enable = ["TUN-NIC-RING", "TUN-CPU-PERF"]
  disable = ["TUN-SWAP"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_node_tuning.t", "enable.#", "2"),
				testAccTuning(t, "performance TUN-CPU-PERF,TUN-NIC-RING/TUN-SWAP"),
			)},
			{Config: tuningCfg("performance", `enable = ["TUN-UNKNOWN"]`),
				ExpectError: regexpMust(`TUN-UNKNOWN`)},
		},
	})
}
