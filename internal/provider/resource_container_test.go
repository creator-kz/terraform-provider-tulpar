// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func ctCfg(size int, net string, started bool) string {
	return fmt.Sprintf(`
resource "tulpar_container" "ct" {
  cluster    = "c1"
  vmid       = 9401
  node       = "evi01"
  name       = "acc-ct"
  ostemplate = "local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst"
  storage    = "ceph-vm"
  size_gib   = %d
  cores      = 1
  memory     = 512
  password   = "Acc-ct-pa55word!"
  tags       = ["acc"]
  network    = { %s }
  started    = %t
}`, size, net, started)
}

func testAccCTGone(t *testing.T, vmid int) {
	resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: fmt.Sprintf("/containers/c1/%d/config", vmid)})
	if err != nil {
		t.Fatal(err)
	}
	var c vmConfig
	if err := resp.JSON(&c); err != nil {
		t.Fatal(err)
	}
	if c.Guest.Status == "running" {
		testAccCall(t, "POST", fmt.Sprintf("/containers/c1/%d/power/stop", vmid), nil, map[string]any{})
	}
	testAccCall(t, "DELETE", fmt.Sprintf("/containers/c1/%d", vmid), url.Values{"confirm": {c.str("hostname")}}, nil)
}

// TestAccContainer: a container from a template with an address; imported; its disk grown, its adapter changed,
// started; deleted outside — made again; its disk does not shrink.
func TestAccContainer(t *testing.T) {
	first := `bridge = "vmbr0", ip = "10.10.0.70/24", gw = "10.10.0.1"`
	second := `bridge = "vmbr0", ip = "10.10.0.71/24", gw = "10.10.0.1", vlan = 100, firewall = true`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/containers/c1/9401/config"),
		Steps: []resource.TestStep{
			{Config: ctCfg(8, first, false), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_container.ct", "id", "c1/9401"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "size_gib", "8"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "network.ip", "10.10.0.70/24"),
				resource.TestCheckResourceAttrSet("tulpar_container.ct", "network.mac"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "privileged", "false"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "started", "false"),
			)},
			{ResourceName: "tulpar_container.ct", ImportState: true, ImportStateId: "c1/9401", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"ostemplate", "password", "ssh_keys"}},
			{Config: ctCfg(12, second, true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_container.ct", "size_gib", "12"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "network.vlan", "100"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "network.ip", "10.10.0.71/24"),
				resource.TestCheckResourceAttr("tulpar_container.ct", "started", "true"),
			)},
			{PreConfig: func() { testAccCTGone(t, 9401) }, Config: ctCfg(12, second, true),
				Check: resource.TestCheckResourceAttr("tulpar_container.ct", "size_gib", "12")},
			{Config: ctCfg(10, second, true), PlanOnly: true, ExpectError: says("A disk does not shrink")},
		},
	})
}

func ctExtrasCfg(more, mounts string) string {
	return fmt.Sprintf(`
resource "tulpar_container" "cx" {
  cluster    = "c1"
  vmid       = 9402
  node       = "evi01"
  name       = "acc-cx"
  ostemplate = "local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst"
  storage    = "ceph-vm"
  password   = "Acc-cx-pa55word!"
  network    = { bridge = "vmbr0" }
  %s
  %s
  started    = false
}`, more, mounts)
}

// TestAccContainerMoreNetworksAndMounts (1.0.0): a container with a second adapter and a mount point; imported with
// them; the adapter changed and a third added, the mount point grown and a second added; the third adapter removed;
// a mount point taken away, shrunk or given another path — refused in the plan; the lists left out — not managed.
func TestAccContainerMoreNetworksAndMounts(t *testing.T) {
	one := `more_networks = [{ bridge = "vmbr0", vlan = 20, ip = "10.20.0.5/24" }]`
	two := `more_networks = [{ bridge = "vmbr0", vlan = 21, ip = "10.20.0.5/24" }, { bridge = "vmbr0", ip = "dhcp" }]`
	m1 := `mounts = [{ path = "/data", storage = "ceph-vm", size_gib = 4 }]`
	m2 := `mounts = [{ path = "/data", storage = "ceph-vm", size_gib = 6 }, { path = "/logs", storage = "ceph-vm", size_gib = 2 }]`
	const ct = "tulpar_container.cx"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/containers/c1/9402/config"),
		Steps: []resource.TestStep{
			{Config: ctExtrasCfg(one, m1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ct, "more_networks.#", "1"),
				resource.TestCheckResourceAttr(ct, "more_networks.0.vlan", "20"),
				resource.TestCheckResourceAttr(ct, "more_networks.0.ip", "10.20.0.5/24"),
				resource.TestCheckResourceAttrSet(ct, "more_networks.0.mac"),
				resource.TestCheckResourceAttr(ct, "mounts.#", "1"),
				resource.TestCheckResourceAttr(ct, "mounts.0.path", "/data"),
				resource.TestCheckResourceAttr(ct, "mounts.0.storage", "ceph-vm"),
				resource.TestCheckResourceAttr(ct, "mounts.0.size_gib", "4"),
			)},
			{ResourceName: ct, ImportState: true, ImportStateId: "c1/9402", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"ostemplate", "password", "ssh_keys"}},
			{Config: ctExtrasCfg(two, m2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ct, "more_networks.#", "2"),
				resource.TestCheckResourceAttr(ct, "more_networks.0.vlan", "21"),
				resource.TestCheckResourceAttr(ct, "more_networks.1.ip", "dhcp"),
				resource.TestCheckResourceAttr(ct, "mounts.#", "2"),
				resource.TestCheckResourceAttr(ct, "mounts.0.size_gib", "6"),
				resource.TestCheckResourceAttr(ct, "mounts.1.path", "/logs"),
				resource.TestCheckResourceAttr(ct, "mounts.1.size_gib", "2"),
			)},
			{Config: ctExtrasCfg(one, m2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ct, "more_networks.#", "1"),
				resource.TestCheckResourceAttr(ct, "more_networks.0.vlan", "20"),
			)},
			{Config: ctExtrasCfg(one, m1), PlanOnly: true, ExpectError: says("A mount point stays")},
			{Config: ctExtrasCfg(one, `mounts = [{ path = "/data", storage = "ceph-vm", size_gib = 5 }, `+
				`{ path = "/logs", storage = "ceph-vm", size_gib = 2 }]`), PlanOnly: true, ExpectError: says("A disk does not shrink")},
			{Config: ctExtrasCfg(one, `mounts = [{ path = "/srv", storage = "ceph-vm", size_gib = 6 }, `+
				`{ path = "/logs", storage = "ceph-vm", size_gib = 2 }]`), PlanOnly: true,
				ExpectError: says("A mount point's path stays")},
			{Config: ctExtrasCfg("", ""), PlanOnly: true},
		},
	})
}
