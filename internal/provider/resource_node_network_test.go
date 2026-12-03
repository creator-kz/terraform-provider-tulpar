// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func nodeNetCfg(bridge string) string {
	return fmt.Sprintf(`
resource "tulpar_node_network" "br" {
  node  = "evi03"
  iface = "vmbr7"
  type  = "bridge"
  cidr  = "10.70.0.13/24"
  %s
}

resource "tulpar_node_network" "vlan" {
  node  = "evi03"
  iface = "${tulpar_node_network.br.iface}.70"
  type  = "vlan"
  cidr  = "10.71.0.13/24"
}`, bridge)
}

// testAccIfaces: a node's interfaces as the API reads them — each iface → its row (absent: gone); nothing pending.
func testAccIfaces(t *testing.T, node string, check func(map[string]map[string]any) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/nodes/" + node + "/network"})
		if err != nil {
			return err
		}
		var st struct {
			Ifaces  []map[string]any `json:"ifaces"`
			Pending bool             `json:"pending"`
			Net     struct {
				Pending bool `json:"pending"`
			} `json:"net"`
		}
		if err := resp.JSON(&st); err != nil {
			return err
		}
		if st.Pending || st.Net.Pending {
			return fmt.Errorf("%s: changes wait to be applied", node)
		}
		rows := map[string]map[string]any{}
		for _, r := range st.Ifaces {
			rows[fmt.Sprint(r["iface"])] = r
		}
		return check(rows)
	}
}

// TestAccNodeNetwork: a bridge and a VLAN on it made and applied with rollback (nothing left pending, a plan after
// it empty); imported; a change made in between refused; changed (MTU set; its port, its comment removed); the VLAN
// deleted outside — made again; destroyed — gone from the node.
func TestAccNodeNetwork(t *testing.T) {
	first := `bridge_ports      = ["eno2"]
  bridge_vlan_aware = true
  comments          = "acc"`
	second := `bridge_vlan_aware = true
  mtu               = 9000`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccIfaces(t, "evi03", func(rows map[string]map[string]any) error {
			for _, n := range []string{"vmbr7", "vmbr7.70"} {
				if rows[n] != nil {
					return fmt.Errorf("%s is still on evi03", n)
				}
			}
			return nil
		}),
		Steps: []resource.TestStep{
			{Config: `resource "tulpar_node_network" "x" {
  node    = "evi03"
  iface   = "vmbr8"
  type    = "bridge"
  gateway = "10.80.0.1"
}`, PlanOnly: true, ExpectError: says("gateway needs cidr")},
			{Config: `resource "tulpar_node_network" "x" {
  node    = "evi03"
  iface   = "vmbr8"
  type    = "bridge"
  cidr    = "10.80.0.13/24"
  gateway = "10.81.0.1"
}`, PlanOnly: true, ExpectError: says("gateway must be in the subnet of cidr")},
			{Config: `resource "tulpar_node_network" "x" {
  node  = "evi03"
  iface = "bond7"
  type  = "bond"
}`, PlanOnly: true, ExpectError: says(`type "bond" needs slaves`)},
			{Config: `resource "tulpar_node_network" "x" {
  node      = "evi03"
  iface     = "bond7"
  type      = "bond"
  slaves    = ["eno2"]
  bond_mode = "active-backup"
  bond_xmit_hash_policy = "layer2"
}`, PlanOnly: true, ExpectError: says(`bond_xmit_hash_policy is of a bond in "802.3ad" or "balance-xor"`)},
			{Config: `resource "tulpar_node_network" "x" {
  node    = "evi03"
  iface   = "vmbr7.70"
  type    = "vlan"
  vlan_id = 70
}`, PlanOnly: true, ExpectError: says("takes vlan_raw_device and vlan_id from its name")},
			{Config: `resource "tulpar_node_network" "x" {
  node  = "evi03"
  iface = "vlan70"
  type  = "vlan"
}`, PlanOnly: true, ExpectError: says(`a VLAN named like "vlan20" needs vlan_raw_device and vlan_id`)},
			{Config: `resource "tulpar_node_network" "x" {
  node         = "evi03"
  iface        = "vlan70"
  type         = "vlan"
  bridge_ports = ["eno2"]
}`, PlanOnly: true, ExpectError: says(`bridge_ports is of an interface of type "bridge"`)},
			{Config: nodeNetCfg(first), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_node_network.br", "id", "evi03/vmbr7"),
				resource.TestCheckResourceAttr("tulpar_node_network.br", "pending", "false"),
				resource.TestCheckResourceAttr("tulpar_node_network.br", "autostart", "true"),
				resource.TestCheckResourceAttr("tulpar_node_network.vlan", "vlan_raw_device", "vmbr7"),
				resource.TestCheckResourceAttr("tulpar_node_network.vlan", "vlan_id", "70"),
				testAccIfaces(t, "evi03", func(rows map[string]map[string]any) error {
					br, vl := rows["vmbr7"], rows["vmbr7.70"]
					if br == nil || vl == nil || fmt.Sprint(br["bridge_ports"]) != "eno2" || fmt.Sprint(br["active"]) != "1" ||
						fmt.Sprint(vl["active"]) != "1" {
						return fmt.Errorf("evi03: %v, %v", br, vl)
					}
					return nil
				}),
			)},
			{ResourceName: "tulpar_node_network.br", ImportState: true, ImportStateId: "evi03/vmbr7",
				ImportStateVerify: true},
			{ResourceName: "tulpar_node_network.vlan", ImportState: true, ImportStateId: "evi03/vmbr7.70",
				ImportStateVerify: true},
			{Config: nodeNetCfg(strings.Replace(first, `"acc"`, `"acc2"`, 1)), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/nodes/evi03/network/vmbr7", map[string]any{"cidr": "10.70.0.13/24", "bridge_ports": "eno2",
						"bridge_vlan_aware": true, "comments": "outside", "autostart": true}}}}},
			{Config: nodeNetCfg(second), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_node_network.br", "mtu", "9000"),
				resource.TestCheckNoResourceAttr("tulpar_node_network.br", "comments"),
				resource.TestCheckNoResourceAttr("tulpar_node_network.br", "bridge_ports"),
				testAccIfaces(t, "evi03", func(rows map[string]map[string]any) error {
					if br := rows["vmbr7"]; br == nil || br["bridge_ports"] != nil || br["comments"] != nil ||
						fmt.Sprint(br["mtu"]) != "9000" {
						return fmt.Errorf("evi03: vmbr7 %v", br)
					}
					return nil
				}),
			)},
			{PreConfig: func() {
				testAccCall(t, "DELETE", "/nodes/evi03/network/vmbr7.70", nil, nil)
				testAccCall(t, "POST", "/nodes/evi03/network/apply", nil, map[string]any{})
			}, Config: nodeNetCfg(second), Check: testAccIfaces(t, "evi03", func(rows map[string]map[string]any) error {
				if rows["vmbr7.70"] == nil {
					return fmt.Errorf("evi03: vmbr7.70 not made again")
				}
				return nil
			})},
		},
	})
}

func TestDotted(t *testing.T) {
	for in, want := range map[string]string{"vmbr1.20": "vmbr1 20 true", "bond0.4094": "bond0 4094 true",
		"vlan20": " 0 false", "vmbr1": " 0 false", "a.b.30": "a.b 30 true", "vmbr1.": " 0 false"} {
		dev, tag, ok := dotted(in)
		if got := fmt.Sprintf("%s %d %v", dev, tag, ok); got != want {
			t.Errorf("dotted(%q) = %s, want %s", in, got, want)
		}
	}
}
