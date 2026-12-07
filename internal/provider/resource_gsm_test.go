// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func gsmCfg(host string, version int, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_gsm" "gsm" {
  backend = "provider"
  sms_provider = {
    url      = "https://%s/send"
    form     = { to = "{number}", text = "{text}" }
    ok_match = "OK"
    %s
  }
  notify_numbers          = ["+77010000009"]
  provider_key_wo         = "key-%d-0001"
  provider_key_wo_version = %d
}`, host, extra, version, version)
}

// testAccGsmSays reads the site's GSM settings and checks them.
func testAccGsmSays(t *testing.T, check func(got map[string]any) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got map[string]any
		testAccGet(t, "/gsm/settings", &got)
		return check(got)
	}
}

// TestAccGsm: the provider of SMS with its key written only; the key does not follow its address to another host
// unless written again (the site's rule, named); the JSON body as JSON text; import; destroying leaves GSM as it is.
func TestAccGsm(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy: testAccGsmSays(t, func(got map[string]any) error {
			if got["backend"] != "provider" {
				return fmt.Errorf("GSM changed on destroy: %v", got["backend"])
			}
			return nil
		}),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_gsm" "gsm" {
  notify_numbers = ["+7 701 000 00 09"]
}`, PlanOnly: true, ExpectError: regexpMust(`(?s)notify_numbers.*as the site keeps`)},
			{Config: `
resource "tulpar_gsm" "gsm" {
  sms_provider = { json_body = "{not json" }
}`, PlanOnly: true, ExpectError: regexpMust(`Not JSON`)},
			{Config: gsmCfg("sms.example.net", 1, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_gsm.gsm", "id", "gsm"),
				resource.TestCheckResourceAttr("tulpar_gsm.gsm", "enabled", "false"),
				resource.TestCheckResourceAttr("tulpar_gsm.gsm", "secrets_set.#", "1"),
				resource.TestCheckTypeSetElemAttr("tulpar_gsm.gsm", "secrets_set.*", "provider_key"),
				resource.TestCheckResourceAttr("tulpar_gsm.gsm", "sms_provider.method", "POST"),
				resource.TestCheckResourceAttr("tulpar_gsm.gsm", "smpp.port", "2775"),
				resource.TestCheckNoResourceAttr("tulpar_gsm.gsm", "provider_key_wo"),
				testAccGsmSays(t, func(got map[string]any) error {
					p := got["provider"].(map[string]any)
					if got["backend"] != "provider" || p["url"] != "https://sms.example.net/send" ||
						p["form"].(map[string]any)["text"] != "{text}" {
						return fmt.Errorf("the site's GSM: %v", got)
					}
					return nil
				}),
			)},
			// the key stays with its host: another host without the key written again is refused, naming it
			{Config: gsmCfg("sms2.example.net", 1, ""),
				ExpectError: regexpMust(`(?is)ключ провайдера.*адрес\s+изменился|provider's key.*address`)},
			{Config: gsmCfg("sms2.example.net", 2, `json_body = jsonencode({ to = "{number}", text = "{text}" })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_gsm.gsm", "sms_provider.json_body",
						`{"text":"{text}","to":"{number}"}`),
					testAccGsmSays(t, func(got map[string]any) error {
						p := got["provider"].(map[string]any)
						body, _ := p["json_body"].(map[string]any)
						if p["url"] != "https://sms2.example.net/send" || body["to"] != "{number}" {
							return fmt.Errorf("the site's provider: %v", p)
						}
						return nil
					}),
				)},
			{ResourceName: "tulpar_gsm.gsm", ImportState: true, ImportStateId: "gsm", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"provider_key_wo_version"}},
		},
	})
}
