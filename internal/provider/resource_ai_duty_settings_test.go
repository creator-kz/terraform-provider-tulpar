// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func aiDutyCfg(on bool, schedule string) string {
	return fmt.Sprintf(`
resource "tulpar_ai_duty_settings" "duty" {
  skills_enabled = %t
  skills = {
    "rootfs-cleanup" = false
  }
  procedures = {
    "digest" = {
      enabled  = true
      schedule = %q
      mail     = true
    }
  }
}`, on, schedule)
}

// testAccAiDutySays reads the AI on duty's settings as the site keeps them and checks them.
func testAccAiDutySays(t *testing.T, check func(s map[string]any) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got struct {
			Settings map[string]any `json:"settings"`
		}
		testAccGet(t, "/ai/duty", &got)
		return check(got.Settings)
	}
}

// TestAccAiDutySettings: the switch of the skills, one skill and one procedure managed — the rest left as the site has
// them; imported as «ai-duty»; destroy leaves the settings.
func TestAccAiDutySettings(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccAiDutySays(t, func(s map[string]any) error {
			if s["skills_enabled"] != true {
				return fmt.Errorf("the settings changed on destroy: %v", s)
			}
			return nil
		}),
		Steps: []resource.TestStep{
			{Config: aiDutyCfg(false, "daily 07:30"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ai_duty_settings.duty", "id", "ai-duty"),
				resource.TestCheckResourceAttr("tulpar_ai_duty_settings.duty", "skills.%", "1"),
				resource.TestCheckResourceAttr("tulpar_ai_duty_settings.duty", "procedures.digest.telegram", "true"),
				testAccAiDutySays(t, func(s map[string]any) error {
					skills, _ := s["skills"].(map[string]any)
					digest, _ := s["procedures"].(map[string]any)["digest"].(map[string]any)
					if s["skills_enabled"] != false || skills["rootfs-cleanup"] != false || skills["time-resync"] != true ||
						digest["schedule"] != "daily 07:30" || digest["mail"] != true {
						return fmt.Errorf("the site's settings: %v", s)
					}
					return nil
				}))},
			{Config: aiDutyCfg(true, "weekly mon 08:00"), Check: testAccAiDutySays(t, func(s map[string]any) error {
				digest, _ := s["procedures"].(map[string]any)["digest"].(map[string]any)
				if s["skills_enabled"] != true || digest["schedule"] != "weekly mon 08:00" {
					return fmt.Errorf("the site's settings: %v", s)
				}
				return nil
			})},
			{ResourceName: "tulpar_ai_duty_settings.duty", ImportState: true, ImportStateId: "ai-duty",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"skills", "procedures"}},
			{Config: aiDutyCfg(true, "at noon"), ExpectError: says("«daily 09:00» или «weekly mon 09:00»")},
		},
	})
}
