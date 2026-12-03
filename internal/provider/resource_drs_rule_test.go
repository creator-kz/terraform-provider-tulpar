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

func drsRuleCfg(apartExtra, pinExtra string) string {
	return fmt.Sprintf(`
resource "tulpar_drs_rule" "apart" {
  cluster = "c1"
  name    = "acc-apart"
  type    = "apart"
  guests  = [101, 103]
  %s
}

resource "tulpar_drs_rule" "pin" {
  cluster = "c1"
  name    = "acc-pin"
  type    = "node"
  guests  = [101]
  nodes   = ["evi01", "evi02"]
  %s
}`, apartExtra, pinExtra)
}

// testAccNoDRSRules: none of these rules is in the cluster's DRS.
func testAccNoDRSRules(t *testing.T, cluster string, names ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: "/drs/" + cluster})
		if err != nil {
			return err
		}
		var st struct {
			Rules []struct {
				Name string `json:"name"`
			} `json:"rules"`
		}
		if err := resp.JSON(&st); err != nil {
			return err
		}
		for _, r := range st.Rules {
			for _, n := range names {
				if r.Name == n {
					return fmt.Errorf("the DRS rule %s is still there", n)
				}
			}
		}
		return nil
	}
}

// TestAccDRSRule: two rules (VMs apart; VMs on nodes); imported; a change made in between refused; changed; deleted
// outside — made again.
func TestAccDRSRule(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccNoDRSRules(t, "c1", "acc-apart", "acc-pin"),
		Steps: []resource.TestStep{
			{Config: `resource "tulpar_drs_rule" "x" {
  cluster = "c1"
  name    = "acc-x"
  type    = "node"
  guests  = [101]
}`, PlanOnly: true, ExpectError: says(`type "node" needs nodes`)},
			{Config: `resource "tulpar_drs_rule" "x" {
  cluster = "c1"
  name    = "acc-x"
  type    = "apart"
  guests  = [101]
}`, PlanOnly: true, ExpectError: says(`type "apart" needs two guests or more`)},
			{Config: drsRuleCfg("", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_drs_rule.apart", "id", "c1/acc-apart"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.apart", "policy", "must"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.apart", "guests.#", "2"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.pin", "negative", "false"),
			)},
			{ResourceName: "tulpar_drs_rule.pin", ImportState: true, ImportStateId: "c1/acc-pin", ImportStateVerify: true},
			{ResourceName: "tulpar_drs_rule.apart", ImportState: true, ImportStateId: "c1/acc-apart",
				ImportStateVerify: true},
			{Config: drsRuleCfg(`policy = "should"`, ""), ExpectError: staleSays, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT", "/drs/c1/rules/acc-apart",
					map[string]any{"type": "together", "guests": []int{101, 103}}}}}},
			{Config: drsRuleCfg(`policy = "should"`, `negative = true
  policy   = "should"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_drs_rule.apart", "type", "apart"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.apart", "policy", "should"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.pin", "policy", "should"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.pin", "negative", "true"),
			)},
			{PreConfig: func() { testAccCall(t, "DELETE", "/drs/c1/rules/acc-pin", nil, nil) }, Config: drsRuleCfg(
				`policy = "should"`, `negative = true
  policy   = "should"`), Check: resource.TestCheckResourceAttr("tulpar_drs_rule.pin", "negative", "true")},
		},
	})
}
