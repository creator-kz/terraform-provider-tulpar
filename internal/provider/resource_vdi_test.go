// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// VDI (Tulpar 1.33, the capability «vdi»): the fake site has an automated pool «office» of the template 9000, a farm
// «rds» (web1) with the application «excel», the station group «hall», the client policies «standard» and «kiosk», an
// entitlement of «pool:office» and a thin client «tc-hall»; the VMs desk1 (104) and rds1 (105) are free.

func farmCfg(maxSessions int) string {
	return fmt.Sprintf(`
resource "tulpar_vdi_farm" "rds" {
  name         = "acc-rds"
  cluster      = "c1"
  hosts        = [105]
  max_sessions = %d
}
`, maxSessions)
}

// TestAccVdiFarm: a farm made (its defaults read back), imported, changed, a change made in between refused, destroyed.
func TestAccVdiFarm(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vdi/farms/acc-rds"),
		Steps: []resource.TestStep{
			{Config: farmCfg(5), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_farm.rds", "id", "acc-rds"),
				resource.TestCheckResourceAttr("tulpar_vdi_farm.rds", "hosts.0", "105"),
				resource.TestCheckResourceAttr("tulpar_vdi_farm.rds", "enabled", "true"),
			)},
			{ResourceName: "tulpar_vdi_farm.rds", ImportState: true, ImportStateId: "acc-rds", ImportStateVerify: true},
			{Config: farmCfg(8), Check: resource.TestCheckResourceAttr("tulpar_vdi_farm.rds", "max_sessions", "8")},
			{Config: farmCfg(9), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{changedBetween{t, "PUT",
					"/vdi/farms/acc-rds", map[string]any{"cluster": "c1", "hosts": []any{105}, "max_sessions": 7}}}}},
			{Config: farmCfg(9), Check: resource.TestCheckResourceAttr("tulpar_vdi_farm.rds", "max_sessions", "9")},
		},
	})
}

func poolCfg(extra string) string {
	return fmt.Sprintf(`
resource "tulpar_vdi_pool" "desks" {
  name      = "acc-desks"
  cluster   = "c1"
  type      = "automated"
  template  = 9000
  protocols = ["spice", "html5"]
  %s
}

resource "tulpar_vdi_pool" "manual" {
  name      = "acc-manual"
  title     = "Ручные"
  cluster   = "c1"
  type      = "manual"
  vms       = [104]
  protocols = ["rdp"]
}
`, extra)
}

// TestAccVdiPool: an automated and a manual pool made with the site's defaults, imported, changed, destroyed (the
// destruction confirms the pool's name).
func TestAccVdiPool(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vdi/pools/acc-desks", "/vdi/pools/acc-manual"),
		Steps: []resource.TestStep{
			{Config: poolCfg(""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "naming", "acc-desks-{n}"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "max", "10"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "clone", "linked"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "refresh", "on_logoff"),
				resource.TestCheckResourceAttrSet("tulpar_vdi_pool.desks", "vmid_start"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.manual", "vms.0", "104"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.manual", "refresh", "never"),
				resource.TestCheckNoResourceAttr("tulpar_vdi_pool.manual", "template"),
			)},
			{ResourceName: "tulpar_vdi_pool.desks", ImportState: true, ImportStateId: "acc-desks",
				ImportStateVerify: true},
			{Config: poolCfg("max = 4\n  min = 0\n  spare = 0"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "max", "4"),
				resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "naming", "acc-desks-{n}"),
			)},
			{Config: poolCfg(`assignment = "dedicated"` + "\n  refresh = \"on_logoff\""),
				ExpectError: regexpMust(`(?s)on_logoff.*floating`)},
			{Config: poolCfg(`vms = [104]`), ExpectError: regexpMust(`(?s)manual.*vms|vms.*manual`)},
			// a refresh left out follows the assignment: the site's «never» for a dedicated pool, not the state's
			{Config: poolCfg("max = 4\n  min = 0\n  spare = 0\n  assignment = \"dedicated\""),
				Check: resource.TestCheckResourceAttr("tulpar_vdi_pool.desks", "refresh", "never")},
		},
	})
}

func appCfg(program, evi string) string {
	return fmt.Sprintf(`
resource "tulpar_vdi_app" "word" {
  name    = "acc-word"
  farm    = "rds"
  program = %q
}

resource "tulpar_vdi_entitlement" "word" {
  to       = "app:${tulpar_vdi_app.word.name}"
  subjects = ["user:ivanov@pam", "group:office@corp", %q]
}
`, program, evi)
}

// TestAccVdiAppAndEntitlement: an application of the site's farm and who may use it (keyed by its target).
func TestAccVdiAppAndEntitlement(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vdi/apps/acc-word", "/vdi/entitlements/app:acc-word"),
		Steps: []resource.TestStep{
			{Config: appCfg("||winword", "user:auditor@evi"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_app.word", "enabled", "true"),
				resource.TestCheckResourceAttr("tulpar_vdi_entitlement.word", "id", "app:acc-word"),
				resource.TestCheckResourceAttr("tulpar_vdi_entitlement.word", "subjects.#", "3"),
				resource.TestCheckResourceAttr("tulpar_vdi_entitlement.word", "subjects.2", "user:auditor@evi"),
			)},
			{ResourceName: "tulpar_vdi_entitlement.word", ImportState: true, ImportStateId: "app:acc-word",
				ImportStateVerify: true},
			// EVI's accounts are read as «@evi»: the other spelling would never be read back
			{Config: appCfg("||winword", "user:auditor@pve"), ExpectError: regexpMust(`(?s)auditor@evi`)},
			{Config: appCfg("||winword /safe", "user:auditor@evi"),
				Check: resource.TestCheckResourceAttr("tulpar_vdi_app.word", "program", "||winword /safe")},
		},
	})
}

const stationsCfg = `
resource "tulpar_vdi_station_group" "lab" {
  name = "acc-lab"
  hosts = [
    { name = "pc1", address = "10.20.40.11", mac = "00:11:22:33:44:55" },
    { name = "pc2", address = "10.20.40.12", port = 3390, enabled = false },
  ]
  wake = { broadcast = "10.20.40.255" }
}

resource "tulpar_vdi_client_policy" "lab" {
  name        = "acc-lab"
  protocols   = ["rdp"]
  autoconnect = "station:${tulpar_vdi_station_group.lab.name}"
  keyboard    = "us,kk"
}
`

// TestAccVdiStationsAndClientPolicy: a station group (its stations and Wake-on-LAN) and a client policy that connects
// to it at once (the policy's other settings — the site's defaults).
func TestAccVdiStationsAndClientPolicy(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vdi/station-groups/acc-lab", "/vdi/client-policies/acc-lab"),
		Steps: []resource.TestStep{
			{Config: stationsCfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_station_group.lab", "hosts.1.port", "3390"),
				resource.TestCheckResourceAttr("tulpar_vdi_station_group.lab", "assignment", "floating"),
				resource.TestCheckResourceAttr("tulpar_vdi_client_policy.lab", "on_disconnect", "menu"),
				resource.TestCheckResourceAttr("tulpar_vdi_client_policy.lab", "usb", "false"),
			)},
			{ResourceName: "tulpar_vdi_station_group.lab", ImportState: true, ImportStateId: "acc-lab",
				ImportStateVerify: true},
			{ResourceName: "tulpar_vdi_client_policy.lab", ImportState: true, ImportStateId: "acc-lab",
				ImportStateVerify: true},
		},
	})
}

// TestAccVdiObjectOfTheSiteIsLeftAlone: a farm named as the site's own is refused with how to import it, and nothing
// is recorded — the site's farm stays.
func TestAccVdiObjectOfTheSiteIsLeftAlone(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_vdi_farm" "rds" {
  name    = "rds"
  cluster = "c1"
  hosts   = [105]
}
`, ExpectError: regexpMust(`(?s)exists.*terraform import`)},
			{Config: `
resource "tulpar_vdi_pool" "hall" {
  name      = "hall"
  cluster   = "c1"
  type      = "manual"
  vms       = [104]
  protocols = ["rdp"]
}
`, ExpectError: regexpMust(`(?s)name is taken.*pools,\s+farms,\s+applications\s+and\s+station\s+groups`)},
		},
	})
	got := map[string]any{}
	testAccGet(t, "/vdi/farms/rds", &got)
	if fmt.Sprint(got["hosts"]) != "[101]" {
		t.Fatalf("the site's farm changed: %v", got)
	}
}

// TestAccVdiDataSources: the desktops of a pool, the sessions and the thin clients of the site.
func TestAccVdiDataSources(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `
data "tulpar_vdi_desktops" "office" {
  pool = "office"
}
data "tulpar_vdi_sessions" "all" {}
data "tulpar_vdi_devices" "all" {}
`, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.tulpar_vdi_desktops.office", "desktops.#", "0"),
			resource.TestCheckResourceAttr("data.tulpar_vdi_sessions.all", "sessions.#", "0"),
			resource.TestCheckResourceAttr("data.tulpar_vdi_devices.all", "devices.0.name", "tc-hall"),
			resource.TestCheckResourceAttr("data.tulpar_vdi_devices.all", "devices.0.policy", "kiosk"),
		)}},
	})
}

// TestAccVdiWithoutLicence: a site whose licence lacks «vdi» is named as such before anything is planned.
func TestAccVdiWithoutLicence(t *testing.T) {
	api := os.Getenv("TULPAR_NOVDI_API")
	if api == "" {
		t.Skip("TULPAR_NOVDI_API: the fake site's port without «vdi»")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: fmt.Sprintf(`
provider "tulpar" {
  endpoint = %q
}
resource "tulpar_vdi_farm" "rds" {
  name    = "acc-nolic"
  cluster = "c1"
  hosts   = [105]
}
`, api), ExpectError: regexpMust(`(?s)lacks vdi.*function vdi`)}},
	})
}

func settingsCfg(title string) string {
	return fmt.Sprintf(`
resource "tulpar_vdi_settings" "site" {
  enabled = true
  portal = {
    title         = %q
    session_hours = 8
  }
  rdp_gateway = {
    enabled = true
    address = "vdi.example.org"
  }
}
`, title)
}

// TestAccVdiSettings: the section's settings — one per site — set, imported, changed; destroyed, they stay as they are
// (VDI is not switched off), and the test puts the site's own back.
func TestAccVdiSettings(t *testing.T) {
	t.Cleanup(func() {
		if os.Getenv("TF_ACC") != "" {
			testAccCall(t, "PUT", "/vdi/settings", nil, map[string]any{"enabled": true,
				"rdp_gateway": map[string]any{"enabled": true, "address": "vdi.example.org"}})
		}
	})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			got := map[string]any{}
			testAccGet(t, "/vdi/settings", &got)
			if portal, _ := got["portal"].(map[string]any); got["enabled"] != true || portal["title"] != "Рабочие места" {
				return fmt.Errorf("destroying the settings changed them: %v", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: settingsCfg("Рабочие места ПМИ"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "id", "settings"),
				resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "portal.session_hours", "8"),
				resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "portal.lockout_fails", "5"),
				resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "policies.concurrency", "4"),
				resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "rdp_gateway.port", "3389"),
			)},
			{ResourceName: "tulpar_vdi_settings.site", ImportState: true, ImportStateId: "settings",
				ImportStateVerify: true},
			{Config: settingsCfg("Рабочие места"),
				Check: resource.TestCheckResourceAttr("tulpar_vdi_settings.site", "portal.title", "Рабочие места")},
		},
	})
}
