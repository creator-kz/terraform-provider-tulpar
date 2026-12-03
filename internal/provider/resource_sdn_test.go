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

func sdnCfg(mtu, tag int, ranges string) string {
	return fmt.Sprintf(`
resource "tulpar_sdn_zone" "z" {
  cluster = "c1"
  zone    = "acczone"
  type    = "vlan"
  bridge  = "vmbr0"
  mtu     = %d
  nodes   = ["evi01", "evi02"]
}
resource "tulpar_sdn_zone" "x" {
  cluster = "c1"
  zone    = "accvx"
  type    = "vxlan"
}
resource "tulpar_sdn_vnet" "v" {
  cluster = "c1"
  vnet    = "accvnet"
  zone    = tulpar_sdn_zone.z.zone
  tag     = %d
  alias   = "acc net (test)"
}
resource "tulpar_sdn_subnet" "s" {
  cluster    = "c1"
  vnet       = tulpar_sdn_vnet.v.vnet
  cidr       = "10.120.0.0/24"
  gateway    = "10.120.0.1"
  snat       = true
  dhcp_range = [%s]
}`, mtu, tag, ranges)
}

// testAccNothingPending checks through the API that no change of a cluster's SDN waits to be applied.
func testAccNothingPending(t *testing.T, cluster string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/sdn/" + cluster})
		if err != nil {
			return err
		}
		var st map[string]any
		if err := resp.JSON(&st); err != nil {
			return err
		}
		for _, kind := range []string{"zones", "vnets", "subnets"} {
			rows, _ := st[kind].([]any)
			for _, x := range rows {
				if r, _ := x.(map[string]any); r != nil && r["pending_state"] != nil {
					return fmt.Errorf("%s of %s waits to be applied: %v", kind, cluster, r)
				}
			}
		}
		return nil
	}
}

// TestAccSDN: a zone, a VNet and a subnet — each change applied in the cluster, the plan empty after; a change made
// in the console and not applied is applied by the next apply; an object deleted outside is made again.
func TestAccSDN(t *testing.T) {
	first := sdnCfg(1450, 120, `"10.120.0.100-10.120.0.150"`)
	second := sdnCfg(1400, 121, `"10.120.0.100-10.120.0.150", "10.120.0.200-10.120.0.220"`)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("A vlan zone needs the nodes' bridge"), Config: `
resource "tulpar_sdn_zone" "bad" {
  cluster = "c1"
  zone    = "accbad"
  type    = "vlan"
}`},
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_sdn_zone.z", "id", "c1/acczone"),
				resource.TestCheckResourceAttr("tulpar_sdn_zone.z", "pending", "false"),
				resource.TestCheckResourceAttr("tulpar_sdn_zone.z", "nodes.#", "2"),
				resource.TestCheckResourceAttrSet("tulpar_sdn_zone.x", "peers.#"),
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v", "id", "c1/accvnet"),
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v", "pending", "false"),
				resource.TestCheckResourceAttr("tulpar_sdn_subnet.s", "id", "c1/accvnet/10.120.0.0/24"),
				resource.TestCheckResourceAttr("tulpar_sdn_subnet.s", "dhcp_range.#", "1"),
				resource.TestCheckResourceAttr("tulpar_sdn_subnet.s", "pending", "false"),
				testAccNothingPending(t, "c1"),
			)},
			{ResourceName: "tulpar_sdn_zone.z", ImportState: true, ImportStateId: "c1/acczone", ImportStateVerify: true},
			{ResourceName: "tulpar_sdn_zone.x", ImportState: true, ImportStateId: "c1/accvx", ImportStateVerify: true},
			{ResourceName: "tulpar_sdn_vnet.v", ImportState: true, ImportStateId: "c1/accvnet", ImportStateVerify: true},
			{ResourceName: "tulpar_sdn_subnet.s", ImportState: true, ImportStateId: "c1/accvnet/10.120.0.0/24",
				ImportStateVerify: true},
			{Config: second, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_sdn_zone.z", "mtu", "1400"),
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v", "tag", "121"),
				resource.TestCheckResourceAttr("tulpar_sdn_subnet.s", "dhcp_range.#", "2"),
				testAccNothingPending(t, "c1"),
			)},
			{ // a change made in the console and not applied: the plan shows it, the apply applies the configuration
				PreConfig: func() {
					testAccCall(t, "PUT", "/sdn/c1/vnets/accvnet", nil, map[string]any{"zone": "acczone", "tag": 121,
						"alias": "by hand", "existing": true})
				},
				Config: second,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_sdn_vnet.v", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_sdn_vnet.v", "alias", "acc net (test)"),
					resource.TestCheckResourceAttr("tulpar_sdn_vnet.v", "pending", "false"),
					testAccNothingPending(t, "c1"),
				)},
			{ // the same settings saved in the console and not applied: only `pending` differs — applied
				PreConfig: func() {
					testAccCall(t, "PUT", "/sdn/c1/zones/acczone", nil, map[string]any{"type": "vlan", "bridge": "vmbr0",
						"mtu": 1400, "nodes": []string{"evi01", "evi02"}, "existing": true})
				},
				Config: second,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_sdn_zone.z", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_sdn_zone.z", "pending", "false"),
					testAccNothingPending(t, "c1"),
				)},
			{ // deleted outside Terraform (and applied): made again
				PreConfig: func() {
					testAccCall(t, "DELETE", "/sdn/c1/vnets/accvnet/subnets/10.120.0.0-24", nil, nil)
					testAccCall(t, "POST", "/sdn/c1/apply", nil, map[string]any{})
				},
				Config: second,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_sdn_subnet.s", "gateway", "10.120.0.1"),
					testAccNothingPending(t, "c1"),
				)},
			{Config: sdnCfg(1350, 121, `"10.120.0.100-10.120.0.150", "10.120.0.200-10.120.0.220"`),
				ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "PUT", path: "/sdn/c1/zones/acczone", body: map[string]any{
						"type": "vlan", "bridge": "vmbr0", "mtu": 1300, "nodes": []string{"evi01", "evi02"},
						"existing": true}}}}},
		},
	})
}

// TestAccSDNParallel: three VNets made in one apply — their applies follow one another, each applied.
func TestAccSDNParallel(t *testing.T) {
	cfg := `
resource "tulpar_sdn_zone" "z" {
  cluster = "c2"
  zone    = "accpar"
  type    = "simple"
}`
	for i := range 3 {
		cfg += fmt.Sprintf(`
resource "tulpar_sdn_vnet" "v%d" {
  cluster = "c2"
  vnet    = "accpar%d"
  zone    = tulpar_sdn_zone.z.zone
}`, i, i)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v0", "pending", "false"),
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v1", "pending", "false"),
				resource.TestCheckResourceAttr("tulpar_sdn_vnet.v2", "pending", "false"),
				testAccNothingPending(t, "c2"),
			)},
		},
	})
}
