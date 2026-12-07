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
