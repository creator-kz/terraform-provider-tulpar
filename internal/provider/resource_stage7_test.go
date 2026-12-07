// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// TestAccLicenceKey: a key loaded from its text written only (the fake site's licence of itself), read back by what
// it says; a text that is not a key refused; import by its id; destroying removes the key.
func TestAccLicenceKey(t *testing.T) {
	file := os.Getenv("TULPAR_IAC_LICENCE")
	if file == "" {
		t.Skip("TULPAR_IAC_LICENCE: the fake site's licence of itself is not set")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/licence/keys/IAC-2026-0001"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_licence_key" "site" {
  text_wo         = "not a licence"
  text_wo_version = 1
}`, ExpectError: regexpMust(`Ключ не принят|not taken`)},
			{Config: fmt.Sprintf(`
resource "tulpar_licence_key" "site" {
  text_wo         = file(%q)
  text_wo_version = 1
}`, file), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_licence_key.site", "id", "IAC-2026-0001"),
				resource.TestCheckResourceAttr("tulpar_licence_key.site", "customer", "IaC acceptance"),
				resource.TestCheckResourceAttr("tulpar_licence_key.site", "type", "production"),
				resource.TestCheckResourceAttr("tulpar_licence_key.site", "sockets", "8"),
				resource.TestCheckResourceAttr("tulpar_licence_key.site", "state", "active"),
				resource.TestCheckResourceAttrSet("tulpar_licence_key.site", "not_after"),
				resource.TestCheckNoResourceAttr("tulpar_licence_key.site", "text_wo"),
			)},
			{ResourceName: "tulpar_licence_key.site", ImportState: true, ImportStateId: "IAC-2026-0001",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"text_wo_version"}},
		},
	})
}

// testAccSourceSays reads the site's source of updates and checks it.
func testAccSourceSays(t *testing.T, url, channel, proxy string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var got map[string]any
		testAccGet(t, "/updates/source", &got)
		if got["url"] != url || got["channel"] != channel || got["proxy"] != proxy {
			return fmt.Errorf("the site's source of updates: %v", got)
		}
		return nil
	}
}

// TestAccUpdateSource: the source of updates — its address, channel and proxy; import; destroying leaves it.
func TestAccUpdateSource(t *testing.T) {
	const site = "https://updates.corp.example/tulpar"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccSourceSays(t, site, "testing", "http://proxy.corp.example:3128"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_update_source" "src" {
  url   = "https://updates.corp.example/tulpar"
  proxy = "http://ozek:secret@proxy.corp.example:3128"
}`, PlanOnly: true, ExpectError: regexpMust(`proxy_password_wo`)},
			{Config: `
resource "tulpar_update_source" "src" {
  url     = "https://updates.corp.example/tulpar"
  channel = "testing"
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_update_source.src", "id", "source"),
				resource.TestCheckResourceAttr("tulpar_update_source.src", "proxy", ""),
				resource.TestCheckResourceAttr("tulpar_update_source.src", "proxy_password_set", "false"),
				testAccSourceSays(t, site, "testing", ""),
			)},
			{Config: `
resource "tulpar_update_source" "src" {
  url     = "https://updates.corp.example/tulpar"
  channel = "testing"
  proxy   = "http://proxy.corp.example:3128"
}`, Check: testAccSourceSays(t, site, "testing", "http://proxy.corp.example:3128")},
			{ResourceName: "tulpar_update_source.src", ImportState: true, ImportStateId: "source",
				ImportStateVerify: true},
		},
	})
}

// TestAccUpdateSourceProxyPassword: the proxy's password written only; it does not follow the proxy to another host
// unless written again (the site's rule).
func TestAccUpdateSourceProxyPassword(t *testing.T) {
	cfg := func(host, line string, version int) string {
		return fmt.Sprintf(`
resource "tulpar_update_source" "src" {
  url   = "https://updates.corp.example/tulpar"
  proxy = "http://ozek@%s:3128"
  %s
  proxy_password_wo_version = %d
}`, host, line, version)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg("proxy.corp.example", `proxy_password_wo = "proxy-secret-1"`, 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_update_source.src", "proxy_password_set", "true"),
					resource.TestCheckNoResourceAttr("tulpar_update_source.src", "proxy_password_wo"),
					testAccSourceSays(t, "https://updates.corp.example/tulpar", "stable",
						"http://ozek@proxy.corp.example:3128"),
				)},
			{Config: cfg("proxy2.corp.example", "", 1), ExpectError: regexpMust(`Прокси изменился|proxy changed`)},
			{Config: cfg("proxy2.corp.example", "", 2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_update_source.src", "proxy_password_set", "false"),
				testAccSourceSays(t, "https://updates.corp.example/tulpar", "stable",
					"http://ozek@proxy2.corp.example:3128"),
			)},
		},
	})
}

// testAccAiKeySet checks whether the site keeps the language model's key.
func testAccAiKeySet(t *testing.T, want bool) func(*terraform.State) error {
	return func(*terraform.State) error {
		var got map[string]any
		testAccGet(t, "/ai", &got)
		if got["key_set"] != want {
			return fmt.Errorf("the site's key of the language model: %v, not %v", got["key_set"], want)
		}
		return nil
	}
}

// TestAccAiLlmKey: the key of the language model written only, written again with its version; a key with a space
// refused; destroying removes it.
func TestAccAiLlmKey(t *testing.T) {
	cfg := func(key string, version int) string {
		return fmt.Sprintf(`
resource "tulpar_ai_llm_key" "llm" {
  api_key_wo         = %q
  api_key_wo_version = %d
}`, key, version)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccAiKeySet(t, false),
		Steps: []resource.TestStep{
			{Config: cfg("sk test", 1), ExpectError: regexpMust(`Ключ API|API key`)},
			{Config: cfg("sk-test-0001", 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_ai_llm_key.llm", "key_set", "true"),
				resource.TestCheckNoResourceAttr("tulpar_ai_llm_key.llm", "api_key_wo"),
				testAccAiKeySet(t, true),
			)},
			{Config: cfg("sk-test-0002", 2), Check: testAccAiKeySet(t, true)},
		},
	})
}

// TestAccStage7DataSources: who is on duty now and the calendar; the nodes' releases, the mirror's, the run.
func TestAccStage7DataSources(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_oncall" "duty" {
  enabled   = true
  people    = [{ user = "duty1@evi", phone = "+77010000001" }]
  rotations = [{ name = "main", members = ["duty1@evi"], period = "day", start = "2026-01-05" }]
  overrides = []
  policy    = { levels = [{ after_min = 0, who = "primary", via = ["telegram"] }] }
}

data "tulpar_oncall_duty" "now" {
  depends_on = [tulpar_oncall.duty]
}

data "tulpar_updates" "site" {}
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.tulpar_oncall_duty.now", "enabled", "true"),
				resource.TestCheckResourceAttr("data.tulpar_oncall_duty.now", "primary", "duty1@evi"),
				resource.TestCheckResourceAttrSet("data.tulpar_oncall_duty.now", "until"),
				resource.TestCheckResourceAttrSet("data.tulpar_oncall_duty.now", "calendar.0.from"),
				resource.TestCheckResourceAttr("data.tulpar_oncall_duty.now", "calendar.0.primary", "duty1@evi"),
				resource.TestCheckResourceAttrSet("data.tulpar_updates.site", "nodes.0.node"),
				resource.TestCheckResourceAttrSet("data.tulpar_updates.site", "releases.#"),
			)},
		},
	})
}

// TestAccStage7WithoutLicence: on a site whose licence lacks on-call duty, GSM, the updates and the AI, a plan with
// their resources fails naming the capability, the Tulpar and the licence's function that bring it.
func TestAccStage7WithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOSTAGE7_API")
	if other == "" {
		t.Skip("TULPAR_NOSTAGE7_API: the fake site's second address (a licence without them) is not set")
	}
	t.Setenv("TULPAR_API", other)
	needs := func(fn string) string {
		return "lacks " + fn + ": it needs Tulpar 1.37.0 or later and the site licence's function " + fn
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says(needs("oncall")), Config: `
resource "tulpar_oncall" "duty" {
  enabled = false
}`},
			{PlanOnly: true, ExpectError: says(needs("gsm")), Config: `
resource "tulpar_gsm" "gsm" {
  enabled = false
}`},
			{PlanOnly: true, ExpectError: says(needs("updates")), Config: `
resource "tulpar_update_source" "src" {
  url = "https://updates.corp.example/tulpar"
}`},
			{ExpectError: says(needs("oncall")), Config: `
data "tulpar_oncall_duty" "now" {}`},
		},
	})
}
