// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The fake site's provisioning (Tulpar's tests/iac/fake_site.py): IAC-SRV-01 and IAC-SRV-02 discovered over PXE,
// IAC-SRV-READY installed as the node evi04 of c1; the BMC 10.10.1.9 presents a self-signed certificate.
const (
	untrustedBMC = "10.10.1.9"
	untrustedFP  = "5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A:5A"
)

func bmcCfg(user string, version int, extra string) string {
	return fmt.Sprintf(`
resource "tulpar_bmc" "acc" {
  address             = "10.10.1.8"
  user                = %q
  node                = "evi02"
  password_wo         = "Acc-bmc-pass-%d"
  password_wo_version = %d
  %s
}`, user, version, version, extra)
}

// TestAccBmc: a BMC added with its password written only — never in the plan, the state or an answer; its account
// changed in place (the password kept), a new password's version sent again; a pinned certificate is not
// `insecure`; a BMC is not made without its password (Terraform 1.11+).
func TestAccBmc(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/provision/bmcs/10.10.1.8"),
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: regexpMust(`Missing password_wo`), Config: `
resource "tulpar_bmc" "acc" {
  address = "10.10.1.8"
  user    = "root"
}`},
			{PlanOnly: true, ExpectError: regexpMust(`A pinned certificate is checked`),
				Config: bmcCfg("root", 1, "tls_fingerprint = \""+untrustedFP+"\"\n  insecure = true")},
			{Config: bmcCfg("root", 1, ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_bmc.acc", "id", "10.10.1.8"),
				resource.TestCheckResourceAttr("tulpar_bmc.acc", "password_set", "true"),
				resource.TestCheckResourceAttr("tulpar_bmc.acc", "insecure", "false"),
				resource.TestCheckNoResourceAttr("tulpar_bmc.acc", "password_wo"),
				func(_ *terraform.State) error {
					var got map[string]any
					testAccGet(t, "/provision/bmcs/10.10.1.8", &got)
					if strings.Contains(fmt.Sprint(got), "Acc-bmc-pass") || got["password_set"] != true {
						return fmt.Errorf("the BMC as the API answers it: %v", got)
					}
					return nil
				},
			)},
			{Config: bmcCfg("admin", 1, ""), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_bmc.acc",
					plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_bmc.acc", "user", "admin"),
					resource.TestCheckResourceAttr("tulpar_bmc.acc", "password_set", "true"))},
			{Config: bmcCfg("admin", 2, ""), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_bmc.acc",
					plancheck.ResourceActionUpdate)}}},
		},
	})
}

// TestAccBmcUntrustedCertificate: a BMC whose certificate no trusted CA signed is refused with the fingerprint it
// presents; pinned, it is added (Terraform 1.11+).
func TestAccBmcUntrustedCertificate(t *testing.T) {
	cfg := func(extra string) string {
		return fmt.Sprintf(`
resource "tulpar_bmc" "untrusted" {
  address             = %q
  user                = "root"
  password_wo         = "Acc-bmc-pass-9"
  password_wo_version = 1
  %s
}`, untrustedBMC, extra)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		CheckDestroy:             testAccGone(t, "/provision/bmcs/"+untrustedBMC),
		Steps: []resource.TestStep{
			{Config: cfg(""), ExpectError: regexpMust(`(?s)SHA-256.*5A:5A:5A`)},
			{Config: cfg(`tls_fingerprint = "` + untrustedFP + `"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_bmc.untrusted", "tls_fingerprint", untrustedFP),
				resource.TestCheckResourceAttr("tulpar_bmc.untrusted", "password_set", "true"))},
		},
	})
}

func provisionServerCfg(ip string) string {
	return fmt.Sprintf(`
resource "tulpar_provision_server" "by_serial" {
  serial  = "IAC-SRV-01"
  node    = "evi97"
  ip      = %q
  cluster = "c2"
}

resource "tulpar_provision_server" "by_mac" {
  mac     = "52:54:00:ac:00:02"
  node    = "evi96"
  ip      = "10.10.0.96"
  cluster = "c2"
}`, ip)
}

// siteServer is a server of the fake site as the API lists it, by its serial number.
func siteServer(t *testing.T, serial string) map[string]any {
	var got struct {
		Items []map[string]any `json:"items"`
	}
	testAccGet(t, "/provision/servers", &got)
	for _, s := range got.Items {
		if s["serial"] == serial {
			return s
		}
	}
	t.Fatalf("no server %s on the site", serial)
	return nil
}

// seedHasNode: the site's seed names the node (the nodes of its fabric's model are the seed's).
func seedHasNode(t *testing.T, cluster, node string) bool {
	var got struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	}
	testAccGet(t, "/fabric?cluster="+cluster, &got)
	for _, n := range got.Nodes {
		if n.Name == node {
			return true
		}
	}
	return false
}

// TestAccProvisionServer: two discovered servers approved as nodes — by the serial number and by a MAC; a server
// that never announced itself is refused, saying how to bring it; another address makes it anew (the approval undone,
// then made again); destroyed — rejected, the nodes out of the seed.
func TestAccProvisionServer(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			for _, serial := range []string{"IAC-SRV-01", "IAC-SRV-02"} {
				if s := siteServer(t, serial); s["state"] != "rejected" || s["node"] != nil {
					return fmt.Errorf("after destroy the server %s is %v", serial, s)
				}
			}
			if seedHasNode(t, "c2", "evi97") || seedHasNode(t, "c2", "evi96") {
				return fmt.Errorf("after destroy the seed still names evi96 or evi97")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_provision_server" "nope" {
  serial = "IAC-NOPE"
  node   = "evi95"
  ip     = "10.10.0.95"
}`, ExpectError: regexpMust(`(?s)has not announced itself.*PXE`)},
			{Config: provisionServerCfg("10.10.0.97"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_provision_server.by_serial", "state", "approved"),
				resource.TestCheckResourceAttr("tulpar_provision_server.by_mac", "state", "approved"),
				resource.TestCheckResourceAttrPair("tulpar_provision_server.by_serial", "id",
					"tulpar_provision_server.by_serial", "server_id"),
				func(_ *terraform.State) error {
					if s := siteServer(t, "IAC-SRV-01"); s["node"] != "evi97" || s["ip"] != "10.10.0.97" {
						return fmt.Errorf("the server as the API answers it: %v", s)
					}
					if !seedHasNode(t, "c2", "evi97") || !seedHasNode(t, "c2", "evi96") {
						return fmt.Errorf("the approvals did not write the nodes into the seed")
					}
					return nil
				},
			)},
			{Config: provisionServerCfg("10.10.0.98"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tulpar_provision_server.by_serial",
					plancheck.ResourceActionDestroyBeforeCreate)}},
				Check: resource.TestCheckResourceAttr("tulpar_provision_server.by_serial", "ip", "10.10.0.98")},
		},
	})
}

// TestAccProvisionServerInstalledStays: an installed server imported by its serial number (nothing to change);
// destroyed, it stays the node it is — in the seed and in its cluster.
func TestAccProvisionServerInstalledStays(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if s := siteServer(t, "IAC-SRV-READY"); s["state"] != "ready" || s["node"] != "evi04" {
				return fmt.Errorf("after destroy the installed server is %v", s)
			}
			if !seedHasNode(t, "c1", "evi04") {
				return fmt.Errorf("after destroy the seed lost evi04")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: `
import {
  to = tulpar_provision_server.ready
  id = "serial/IAC-SRV-READY"
}

resource "tulpar_provision_server" "ready" {
  serial  = "IAC-SRV-READY"
  node    = "evi04"
  ip      = "10.10.0.14"
  cluster = "c1"
}`, Check: resource.TestCheckResourceAttr("tulpar_provision_server.ready", "state", "ready"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan()}}},
		},
	})
}

// provisionReadyCfg: the installed server of the fake site with its cluster left out (a site's only cluster is).
const provisionReadyCfg = `
resource "tulpar_provision_server" "ready" {
  serial = "IAC-SRV-READY"
  node   = "evi04"
  ip     = "10.10.0.14"
}`

// TestAccProvisionServerTakenWithoutCluster: a server approved and installed already, made with its cluster left
// out, is taken as it is — the cluster it is in is read, and the next plan is empty.
func TestAccProvisionServerTakenWithoutCluster(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: provisionReadyCfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_provision_server.ready", "state", "ready"),
				resource.TestCheckResourceAttr("tulpar_provision_server.ready", "cluster", "c1"))},
		},
	})
}

// TestAccProvisionServerImportedWithoutCluster: imported by its serial number with its cluster left out, the server
// plans nothing — its cluster is not made anew.
func TestAccProvisionServerImportedWithoutCluster(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
import {
  to = tulpar_provision_server.ready
  id = "serial/IAC-SRV-READY"
}
` + provisionReadyCfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("tulpar_provision_server.ready", plancheck.ResourceActionNoop)}},
				Check: resource.TestCheckResourceAttr("tulpar_provision_server.ready", "cluster", "c1")},
		},
	})
}

// TestAccProvisionDataSources: the servers with where they are, the fabric of c1 from its nodes' reports, the
// controllers with the replica of each standby.
func TestAccProvisionDataSources(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `
data "tulpar_provision_servers" "all" {}

data "tulpar_provision_servers" "ready" {
  state = "ready"
}

data "tulpar_fabric" "c1" {
  cluster = "c1"
}

data "tulpar_fabric" "local" {}

data "tulpar_controllers" "site" {}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_provision_servers.all", "servers.*",
					map[string]string{"serial": "IAC-SRV-READY", "state": "ready", "node": "evi04", "cluster": "c1"}),
				resource.TestCheckResourceAttr("data.tulpar_provision_servers.ready", "servers.#", "1"),
				resource.TestCheckResourceAttr("data.tulpar_provision_servers.ready", "servers.0.macs.0",
					"52:54:00:ac:00:04"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.c1", "id", "fabric/c1"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.c1", "configured", "true"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.c1", "nodes.#", "4"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.c1", "nodes.0.name", "evi01"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.c1", "nodes.0.report", "ok"),
				resource.TestCheckResourceAttr("data.tulpar_fabric.local", "cluster", "c1"),
				resource.TestCheckResourceAttr("data.tulpar_controllers.site", "enabled", "true"),
				resource.TestCheckResourceAttr("data.tulpar_controllers.site", "active", "evi01"),
				resource.TestCheckResourceAttr("data.tulpar_controllers.site", "rows.#", "3"),
				resource.TestCheckTypeSetElemNestedAttrs("data.tulpar_controllers.site", "rows.*",
					map[string]string{"name": "evi02", "role": "standby", "fresh": "true"}),
			)},
		},
	})
}

// TestAccProvisionWithoutLicence: on a site whose licence lacks «provision» and «fabric», a plan with a server fails
// naming the capability and the Tulpar and the licence's function that bring it; so does reading the fabric.
func TestAccProvisionWithoutLicence(t *testing.T) {
	other := os.Getenv("TULPAR_NOPROVISION_API")
	if other == "" {
		t.Skip("TULPAR_NOPROVISION_API: the fake site's second address (a licence without «provision») is not set")
	}
	t.Setenv("TULPAR_API", other)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PlanOnly: true, ExpectError: says("lacks provision: it needs Tulpar 1.36.0 or later and the site " +
				"licence's function provision"), Config: `
resource "tulpar_provision_server" "s" {
  serial = "IAC-SRV-01"
  node   = "evi97"
  ip     = "10.10.0.97"
}`},
			{ExpectError: says("lacks fabric: it needs Tulpar 1.36.0 or later and the site licence's function fabric"),
				Config: `
data "tulpar_fabric" "f" {}`},
		},
	})
}
