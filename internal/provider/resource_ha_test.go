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

func haCfg(state string, restart int, comment string) string {
	c := ""
	if comment != "" {
		c = fmt.Sprintf("comment = %q", comment)
	}
	return fmt.Sprintf(`
resource "tulpar_ha" "vm" {
  cluster     = "c1"
  vmid        = 101
  state       = %q
  max_restart = %d
  %s
}

resource "tulpar_ha" "ct" {
  kind    = "container"
  cluster = "c1"
  vmid    = 103
  state   = "stopped"
}`, state, restart, c)
}

// testAccHAIs: a guest's HA as the API reads it (managed false — not under HA).
func testAccHAIs(t *testing.T, path string, managed bool, comment string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: path})
		if err != nil {
			return err
		}
		var got struct {
			Managed bool   `json:"managed"`
			Comment string `json:"comment"`
		}
		if err := resp.JSON(&got); err != nil {
			return err
		}
		if got.Managed != managed || (managed && got.Comment != comment) {
			return fmt.Errorf("%s: managed %v, comment %q", path, got.Managed, got.Comment)
		}
		return nil
	}
}

// TestAccHA: a VM and a container under HA; imported; changed (its comment removed); a change of it made in between
// refused; taken out of HA outside — put back; destroyed — out of HA.
func TestAccHA(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeTestCheckFunc(testAccHAIs(t, "/vms/c1/101/ha", false, ""),
			testAccHAIs(t, "/containers/c1/103/ha", false, "")),
		Steps: []resource.TestStep{
			{Config: `resource "tulpar_ha" "x" {
  cluster = "c1"
  vmid    = 101
  state   = "running"
}`, PlanOnly: true, ExpectError: says("must be one of")},
			{Config: haCfg("started", 2, "acc"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ha.vm", "id", "vm/c1/101"),
				resource.TestCheckResourceAttr("tulpar_ha.vm", "kind", "vm"),
				resource.TestCheckResourceAttr("tulpar_ha.vm", "max_restart", "2"),
				resource.TestCheckResourceAttr("tulpar_ha.ct", "id", "container/c1/103"),
				resource.TestCheckResourceAttr("tulpar_ha.ct", "state", "stopped"),
				testAccHAIs(t, "/vms/c1/101/ha", true, "acc"),
				testAccHAIs(t, "/containers/c1/103/ha", true, ""),
			)},
			{ResourceName: "tulpar_ha.vm", ImportState: true, ImportStateId: "vm/c1/101", ImportStateVerify: true},
			{ResourceName: "tulpar_ha.ct", ImportState: true, ImportStateId: "container/c1/103", ImportStateVerify: true},
			{Config: haCfg("started", 3, "acc"), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/vms/c1/101/ha",
					map[string]any{"max_restart": 7}}}}},
			{Config: haCfg("stopped", 4, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ha.vm", "state", "stopped"),
				resource.TestCheckResourceAttr("tulpar_ha.vm", "max_restart", "4"),
				resource.TestCheckNoResourceAttr("tulpar_ha.vm", "comment"),
				testAccHAIs(t, "/vms/c1/101/ha", true, ""),
			)},
			{PreConfig: func() { testAccCall(t, "DELETE", "/vms/c1/101/ha", nil, nil) }, Config: haCfg("stopped", 4, ""),
				Check: testAccHAIs(t, "/vms/c1/101/ha", true, "")},
		},
	})
}
