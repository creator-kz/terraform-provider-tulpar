// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func agCfg(policy, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_availability_group" "db" {
  cluster = "c1"
  name    = "acc-db"
  policy  = %q
  members = { vmids = [101], tags = ["acc-db"] }
  %s
}`, policy, extra)
}

// TestAccAvailabilityGroup: a group made, imported, a change of it made in between refused, changed (its policy, its
// nodes, its state; its description removed), deleted outside — made again. Its members keep their HA after it.
func TestAccAvailabilityGroup(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Cleanup(func() { // a group's members keep their HA resources when it goes
				_, _, _ = testAccClient(t).Change(context.Background(), client.Request{Method: "DELETE", Path: "/vms/c1/101/ha"})
			})
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/availability-groups/c1/acc-db"),
		Steps: []resource.TestStep{
			{Config: agCfg("pin_nodes", ""), PlanOnly: true, ExpectError: says(`policy "pin_nodes" needs nodes`)},
			{Config: agCfg("apart", `description = "acc"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "id", "c1/acc-db"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "state", "started"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "strict", "false"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "members.vmids.#", "1"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "description", "acc"),
			)},
			{ResourceName: "tulpar_availability_group.db", ImportState: true, ImportStateId: "c1/acc-db",
				ImportStateVerify: true},
			{Config: agCfg("apart", `description = "acc2"`), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/availability-groups/c1/acc-db", map[string]any{"members": map[string]any{"vmids": []int{101},
						"tags": []string{"acc-db"}}, "policy": "apart", "state": "started", "description": "outside"}}}}},
			{Config: agCfg("pin_nodes", `nodes = ["evi01", "evi02"]
  strict = true
  state  = "stopped"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "policy", "pin_nodes"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "nodes.#", "2"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "strict", "true"),
				resource.TestCheckResourceAttr("tulpar_availability_group.db", "state", "stopped"),
				resource.TestCheckNoResourceAttr("tulpar_availability_group.db", "description"),
			)},
			{PreConfig: func() { testAccCall(t, "DELETE", "/availability-groups/c1/acc-db", nil, nil) },
				Config: agCfg("pin_nodes", `nodes = ["evi01", "evi02"]
  strict = true
  state  = "stopped"`),
				Check: resource.TestCheckResourceAttr("tulpar_availability_group.db", "nodes.#", "2")},
		},
	})
}
