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
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// testAccSettingsSays checks the site's values of a settings section: a key's value, or (nil) its default.
func testAccSettingsSays(t *testing.T, section string, want map[string]any) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			Values   map[string]any `json:"values"`
			Defaults map[string]any `json:"defaults"`
		}
		testAccGet(t, "/settings/"+section, &got)
		for k, v := range want {
			if v == nil {
				v = got.Defaults[k]
			}
			if !jsonEqual(got.Values[k], v) {
				return fmt.Errorf("the site's %s.%s is %v, not %v", section, k, got.Values[k], v)
			}
		}
		return nil
	}
}

const notifySettingsCfg = `
resource "tulpar_settings" "notify" {
  section = "notify"
  values = {
    repeat_hours = 12
    email        = ["duty@corp.example"]
    %s
  }
}`

// TestAccSettings: a section's keys set; a key changed in the console is planned back, a key the configuration does
// not name stays as the console left it; a key taken out goes back to its default; import takes the values that
// differ from the defaults; destroying leaves the settings as they are.
func TestAccSettings(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccSettingsSays(t, "notify", map[string]any{"repeat_hours": 12.0}),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_settings" "bad" {
  section = "notify"
  values  = "repeat_hours=12"
}`, PlanOnly: true, ExpectError: regexpMust(`An object`)},
			{Config: `
resource "tulpar_settings" "bad" {
  section = "notify"
  values  = { repeat_hours = null }
}`, PlanOnly: true, ExpectError: regexpMust(`Leave the key out`)},
			// a write-only key among the values is refused before the plan could show it; so is a key the section
			// does not have
			{Config: `
resource "tulpar_settings" "bad" {
  section = "notify"
  values  = { smtp_password = "plan-leak-1" }
}`, PlanOnly: true, ExpectError: regexpMust(`(?s)values.smtp_password.*write-only: give it in secrets_wo`)},
			{Config: `
resource "tulpar_settings" "bad" {
  section = "notify"
  values  = { repeat_hourz = 12 }
}`, PlanOnly: true, ExpectError: regexpMust(`(?s)The section notify has no repeat_hourz`)},
			{Config: fmt.Sprintf(notifySettingsCfg, `min_severity = "critical"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_settings.notify", "id", "notify"),
				resource.TestCheckResourceAttr("tulpar_settings.notify", "values.repeat_hours", "12"),
				resource.TestCheckResourceAttr("tulpar_settings.notify", "values.email.0", "duty@corp.example"),
				testAccSettingsSays(t, "notify", map[string]any{"repeat_hours": 12.0, "min_severity": "critical",
					"email": []any{"duty@corp.example"}}),
			)},
			{PreConfig: func() {
				testAccCall(t, "PATCH", "/settings/notify", nil, map[string]any{"values": map[string]any{
					"repeat_hours": 6, "ack_hours": 48}})
			}, Config: fmt.Sprintf(notifySettingsCfg, `min_severity = "critical"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_settings.notify", plancheck.ResourceActionUpdate)}},
				Check: testAccSettingsSays(t, "notify", map[string]any{"repeat_hours": 12.0, "ack_hours": 48.0})},
			{Config: fmt.Sprintf(notifySettingsCfg, ``), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("tulpar_settings.notify", "values.min_severity"),
				testAccSettingsSays(t, "notify", map[string]any{"min_severity": nil, "ack_hours": 48.0}),
			)},
			{ResourceName: "tulpar_settings.notify", ImportState: true, ImportStateId: "notify",
				ImportStateCheck: func(s []*terraform.InstanceState) error {
					if len(s) != 1 {
						return fmt.Errorf("%d imported", len(s))
					}
					a := s[0].Attributes
					if a["section"] != "notify" || a["values.repeat_hours"] != "12" || a["values.ack_hours"] != "48" ||
						a["values.email.0"] != "duty@corp.example" {
						return fmt.Errorf("imported: %v", a)
					}
					if _, ok := a["values.min_severity"]; ok {
						return fmt.Errorf("a default imported: %v", a)
					}
					return nil
				}},
		},
	})
}

// TestAccSettingsTwoOfOneSection: two resources of one section, each with keys of its own, are made and changed in one
// apply (each change waits for the other's and carries the section's ETag as it is then); a managed key the console
// changed after the plan still refuses the apply.
func TestAccSettingsTwoOfOneSection(t *testing.T) {
	two := func(repeat, ack int) string {
		return fmt.Sprintf(`
resource "tulpar_settings" "repeat" {
  section = "notify"
  values  = { repeat_hours = %d }
}

resource "tulpar_settings" "ack" {
  section = "notify"
  values  = { ack_hours = %d }
}`, repeat, ack)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: two(10, 30), Check: testAccSettingsSays(t, "notify", map[string]any{"repeat_hours": 10.0,
				"ack_hours": 30.0})},
			{Config: two(11, 31), Check: testAccSettingsSays(t, "notify", map[string]any{"repeat_hours": 11.0,
				"ack_hours": 31.0})},
			{Config: two(12, 31), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				settingsChangedBetween{t: t, values: map[string]any{"repeat_hours": 99}}}},
				ExpectError: regexpMust(`(?s)repeat_hours.*changed in the console since the plan`)},
		},
	})
}

// settingsChangedBetween changes keys of the section notify after Terraform's plan and before its apply.
type settingsChangedBetween struct {
	t      *testing.T
	values map[string]any
}

func (c settingsChangedBetween) CheckPlan(_ context.Context, _ plancheck.CheckPlanRequest, _ *plancheck.CheckPlanResponse) {
	testAccCall(c.t, "PATCH", "/settings/notify", nil, map[string]any{"values": c.values})
}

// TestAccSettingsSecret: a section's write-only keys written when the version changes, never in the state; a plain
// key among the secrets refused without changing the section.
func TestAccSettingsSecret(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_settings" "mail" {
  section            = "notify"
  values             = { smtp_host = "smtp.corp.example", smtp_user = "ozek" }
  secrets_wo         = { smtp_password = "smtp-secret-1" }
  secrets_wo_version = 1
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_settings.mail", "secrets_set.#", "1"),
				resource.TestCheckTypeSetElemAttr("tulpar_settings.mail", "secrets_set.*", "smtp_password"),
				resource.TestCheckNoResourceAttr("tulpar_settings.mail", "secrets_wo"),
			)},
			{Config: `
resource "tulpar_settings" "mail" {
  section            = "notify"
  values             = { smtp_host = "smtp.corp.example", smtp_user = "ozek" }
  secrets_wo         = { smtp_host = "smtp-leak-2" }
  secrets_wo_version = 2
}`, ExpectError: regexpMust(`не секретные\s+параметры|not secret`)},
			{Config: `
resource "tulpar_settings" "mail" {
  section            = "notify"
  values             = { smtp_host = "smtp.corp.example", smtp_user = "ozek" }
  secrets_wo         = { smtp_password = "" }
  secrets_wo_version = 3
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_settings.mail", "secrets_set.#", "0"),
				testAccSettingsSays(t, "notify", map[string]any{"smtp_host": "smtp.corp.example"}),
			)},
		},
	})
}
