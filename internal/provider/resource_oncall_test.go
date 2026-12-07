// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const oncallCfg = `
resource "tulpar_oncall" "duty" {
  enabled = true
  people = [
    { user = "duty1@evi", phone = "%s" },
    { user = "duty2@evi", phone = "+77010000002", call = false },
  ]
  rotations = [
    { name = "main", members = ["duty1@evi", "duty2@evi"], period = "day", start = "2026-03-02" },
  ]
  # no PBX on the test site: the escalation wakes them in Telegram only
  policy = { levels = [{ after_min = 0, who = "primary", via = ["telegram"] }] }
}`

// testAccOncallSays reads the site's on-call settings and checks them.
func testAccOncallSays(t *testing.T, check func(got map[string]any) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got map[string]any
		testAccGet(t, "/oncall/settings", &got)
		return check(got)
	}
}

// TestAccOncall: the people, the rotations; an override added in the console survives an apply that leaves the
// overrides out; a person the site does not know refused; a phone in another form refused before the plan; import;
// destroying leaves the duty as it is.
func TestAccOncall(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccOncallSays(t, func(got map[string]any) error {
			if got["enabled"] != true || len(got["people"].(map[string]any)) != 2 {
				return fmt.Errorf("the duty changed on destroy: %v", got)
			}
			return nil
		}),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_oncall" "duty" {
  people = [{ user = "duty1@evi", phone = "+7 701 000 00 01" }]
}`, PlanOnly: true, ExpectError: regexpMust(`(?s)phone.*as the site keeps`)},
			// the site keeps no weekday for a day's shift, and reads EVI's own accounts as «@evi»: either would never
			// be read back as written
			{Config: `
resource "tulpar_oncall" "duty" {
  rotations = [{ name = "main", members = ["duty1@evi"], period = "day", weekday = 3 }]
}`, PlanOnly: true, ExpectError: regexpMust(`A day's shift has no weekday`)},
			{Config: `
resource "tulpar_oncall" "duty" {
  people    = [{ user = "duty1@pve", phone = "+77010000001" }]
  overrides = [{ user = "duty1@pve", from = "2030-01-01T00:00:00Z", to = "2030-01-02T00:00:00Z" }]
}`, PlanOnly: true, ExpectError: regexpMust(`(?s)Write EVI's accounts as @evi.*duty1@evi`)},
			{Config: `
resource "tulpar_oncall" "duty" {
  people    = [{ user = "ghost7@evi", phone = "+77010000007" }]
  rotations = [{ name = "main", members = ["ghost7@evi"] }]
}`, ExpectError: regexpMust(`нет такой учётной записи|no such account`)},
			{Config: fmt.Sprintf(oncallCfg, "+77010000001"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "id", "oncall"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "people.#", "2"),
				resource.TestCheckTypeSetElemNestedAttrs("tulpar_oncall.duty", "people.*",
					map[string]string{"user": "duty2@evi", "call": "false"}),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "rotations.0.period", "day"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "overrides.#", "0"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "policy.warnings", "never"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "policy.levels.#", "1"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "policy.repeat_min", "5"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "sip.port", "5060"),
				testAccOncallSays(t, func(got map[string]any) error {
					p, _ := got["people"].(map[string]any)["duty1@evi"].(map[string]any)
					if got["enabled"] != true || p["phone"] != "+77010000001" || p["call"] != true {
						return fmt.Errorf("the site's duty: %v", got)
					}
					return nil
				}),
			)},
			{PreConfig: func() {
				var got map[string]any
				testAccGet(t, "/oncall/settings", &got)
				got["overrides"] = []any{map[string]any{"rotation": "main", "user": "duty2@evi",
					"from": "2030-01-01T00:00:00Z", "to": "2030-01-08T00:00:00Z"}}
				delete(got["sip"].(map[string]any), "password_set")
				testAccCall(t, "PUT", "/oncall/settings", nil, got)
			}, Config: fmt.Sprintf(oncallCfg, "+77010000011"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_oncall.duty", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_oncall.duty", "overrides.#", "1"),
					resource.TestCheckResourceAttr("tulpar_oncall.duty", "overrides.0.user", "duty2@evi"),
					testAccOncallSays(t, func(got map[string]any) error {
						p, _ := got["people"].(map[string]any)["duty1@evi"].(map[string]any)
						if len(got["overrides"].([]any)) != 1 || p["phone"] != "+77010000011" {
							return fmt.Errorf("the override did not survive the apply: %v", got)
						}
						return nil
					}),
				)},
			{ResourceName: "tulpar_oncall.duty", ImportState: true, ImportStateId: "oncall", ImportStateVerify: true},
		},
	})
}

// TestAccOncallSipPassword: the PBX's password written only — set with its version, removed by a new version without
// it; never in the state.
func TestAccOncallSipPassword(t *testing.T) {
	cfg := func(pw string, version int) string {
		line := ""
		if pw != "" {
			line = fmt.Sprintf("sip_password_wo = %q", pw)
		}
		return fmt.Sprintf(`
resource "tulpar_oncall" "duty" {
  enabled   = false
  people    = [{ user = "duty1@evi", phone = "+77010000001" }]
  rotations = [{ name = "main", members = ["duty1@evi"] }]
  overrides = []
  sip       = { enabled = false, pbx = "pbx.corp.example", user = "duty" }
  %s
  sip_password_wo_version = %d
}`, line, version)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg("pbx-secret-1", 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "sip_password_set", "true"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "sip.pbx", "pbx.corp.example"),
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "sip.ring_s", "40"),
				resource.TestCheckNoResourceAttr("tulpar_oncall.duty", "sip_password_wo"),
			)},
			{Config: cfg("", 2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_oncall.duty", "sip_password_set", "false"),
				testAccOncallSays(t, func(got map[string]any) error {
					if got["sip"].(map[string]any)["password_set"] != false {
						return fmt.Errorf("the password stayed: %v", got["sip"])
					}
					return nil
				}),
			)},
		},
	})
}
