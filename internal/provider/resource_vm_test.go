// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

const accKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl ops@a"

// testAccVMConfig reads a VM's configuration through the API (for checks behind Terraform's back).
func testAccVMConfig(t *testing.T, vmid int) *vmConfig {
	t.Helper()
	resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: fmt.Sprintf("/vms/c1/%d/config", vmid)})
	if err != nil {
		t.Fatal(err)
	}
	var c vmConfig
	if err := resp.JSON(&c); err != nil {
		t.Fatal(err)
	}
	return &c
}

func testAccVMIs(t *testing.T, vmid int, check func(*vmConfig) error) resource.TestCheckFunc {
	return func(*terraform.State) error { return check(testAccVMConfig(t, vmid)) }
}

// testAccVMGone removes a VM behind Terraform's back (stopped first).
func testAccVMGone(t *testing.T, vmid int) {
	c := testAccVMConfig(t, vmid)
	if c.Guest.Status == "running" {
		testAccCall(t, "POST", fmt.Sprintf("/vms/c1/%d/power/stop", vmid), nil, map[string]any{})
	}
	testAccCall(t, "DELETE", fmt.Sprintf("/vms/c1/%d", vmid), url.Values{"confirm": {c.str("name")}}, nil)
}

func TestDiskShrinkRefusedAtPlan(t *testing.T) {
	d := func(k string, n int64) diskModel {
		return diskModel{Interface: types.StringValue(k), SizeGiB: types.Int64Value(n)}
	}
	was := []diskModel{d("scsi0", 32), d("scsi1", 10)}
	if got := shrinks(was, []diskModel{d("scsi0", 20), d("scsi1", 10)}); len(got) != 1 || got[0] != "scsi0: 32 GiB → 20 GiB" {
		t.Fatalf("%v", got)
	}
	if got := shrinks(was, []diskModel{d("scsi0", 40), d("scsi2", 1)}); len(got) != 0 {
		t.Fatalf("growing, adding and removing refused: %v", got)
	}
	if got := shrinks(was, []diskModel{{Interface: types.StringValue("scsi0"), SizeGiB: types.Int64Unknown()}}); len(got) != 0 {
		t.Fatalf("an unknown size refused: %v", got)
	}
}

func TestVMReadsWhatEVIKeeps(t *testing.T) {
	if got := description("hello\n\nIdempotency-Key: d9d9295cefb37279"); got != "hello" {
		t.Fatalf("%q", got)
	}
	if got := description("Idempotency-Key: x"); got != "" {
		t.Fatalf("%q", got)
	}
	tags, folder := tagsOf("web;tulpar-folder-7;db;tulpar-folder-3")
	if fmt.Sprint(tags) != "[web db]" || folder.ValueInt64() != 3 {
		t.Fatalf("%v %v", tags, folder)
	}
	for v, want := range map[string]int64{"ceph:vm-1-disk-0,size=32G": 32, "c:v,size=600M,iothread=1": 1,
		"c:v,discard=on,size=1T": 1024, "c:v,size=2252M": 3} {
		if got := gib(v); got != want {
			t.Errorf("%s: %d, not %d", v, got, want)
		}
	}
	n := netOf("virtio=bc:24:11:00:00:01,bridge=vmbr0,tag=100,firewall=1,rate=12.5")
	if n.MAC.ValueString() != "BC:24:11:00:00:01" || n.VLAN.ValueInt64() != 100 || !n.Firewall.ValueBool() ||
		n.Rate.ValueFloat64() != 12.5 || n.Model.ValueString() != "virtio" || n.LinkDown.ValueBool() {
		t.Fatalf("%+v", n)
	}
	if !on("enabled=1,fstrim_cloned_disks=1") || on("0") || !on(float64(1)) || on("enabled=0") {
		t.Fatal("flags")
	}
}

func vmImageCfg(cores int, started bool) string {
	return fmt.Sprintf(`
resource "tulpar_vm" "img" {
  cluster = "c1"
  vmid    = 9301
  node    = "evi01"
  name    = "acc-img"
  source  = { image = { volid = "local:import/noble-server-cloudimg-amd64.qcow2", storage = "ceph-vm" } }
  cores   = %d
  memory  = 2048
  tags    = ["acc", "web"]
  disk    = [{ interface = "scsi0", size_gib = 20 }]
  network = [{ bridge = "vmbr0", firewall = true }]
  cloud_init = {
    user         = "ops"
    ssh_keys     = [%q]
    password     = "Acc-pa55word!"
    ip           = [{ address = "10.10.0.50/24", gateway = "10.10.0.1" }]
    nameserver   = ["10.10.0.53"]
    searchdomain = ["corp.example"]
  }
  started = %t
}`, cores, accKey, started)
}

// TestAccVMFromImage: a VM from a disk image with cloud-init (a static address, keys, a password) — the plan empty
// after, imported; a change in place; deleted outside — made again.
func TestAccVMFromImage(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vms/c1/9301/config"),
		Steps: []resource.TestStep{
			{Config: vmImageCfg(2, false), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vm.img", "id", "c1/9301"),
				resource.TestCheckResourceAttr("tulpar_vm.img", "disk.0.size_gib", "20"),
				resource.TestCheckResourceAttr("tulpar_vm.img", "disk.0.storage", "ceph-vm"),
				resource.TestCheckResourceAttrSet("tulpar_vm.img", "network.0.mac"),
				resource.TestCheckResourceAttr("tulpar_vm.img", "cloud_init.ip.0.address", "10.10.0.50/24"),
				resource.TestCheckResourceAttr("tulpar_vm.img", "current_node", "evi01"),
				resource.TestCheckResourceAttr("tulpar_vm.img", "agent", "true"),
				testAccVMIs(t, 9301, func(c *vmConfig) error {
					if c.str("ciuser") != "ops" || c.str("ipconfig0") != "ip=10.10.0.50/24,gw=10.10.0.1" ||
						c.Guest.Status != "stopped" {
						return fmt.Errorf("%v %+v", c.Config, c.Guest)
					}
					return nil
				}),
			)},
			{ResourceName: "tulpar_vm.img", ImportState: true, ImportStateId: "c1/9301", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"source", "cloud_init"}},
			{Config: vmImageCfg(4, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_vm.img", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.img", "cores", "4"),
					resource.TestCheckResourceAttr("tulpar_vm.img", "started", "true"),
				)},
			{PreConfig: func() { testAccVMGone(t, 9301) }, Config: vmImageCfg(4, true),
				Check: resource.TestCheckResourceAttr("tulpar_vm.img", "cores", "4")},
		},
	})
}

// TestAccVMFromTemplate: a linked clone of a template with its cloud-init drive: DHCP, a user.
func TestAccVMFromTemplate(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vms/c1/9302/config"),
		Steps: []resource.TestStep{
			{Config: `
resource "tulpar_vm" "tpl" {
  cluster    = "c1"
  vmid       = 9302
  name       = "acc-clone"
  source     = { clone = { vmid = 9000 } }
  cloud_init = { user = "ops", ip = [{ address = "dhcp" }] }
  started    = false
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vm.tpl", "node", "evi01"),
				resource.TestCheckResourceAttr("tulpar_vm.tpl", "disk.#", "1"),
				resource.TestCheckResourceAttr("tulpar_vm.tpl", "network.0.bridge", "vmbr0"),
				resource.TestCheckResourceAttr("tulpar_vm.tpl", "cloud_init.ip.0.address", "dhcp"),
			)},
		},
	})
}

func vmISOCfg(vmid int, disks, nets string, started bool) string {
	return fmt.Sprintf(`
resource "tulpar_vm" "iso" {
  cluster = "c1"
  vmid    = %d
  node    = "evi01"
  name    = "acc-iso-%d"
  source  = { iso = { volid = "local:iso/debian-13.iso", storage = "ceph-vm" } }
  disk    = [%s]
  network = [%s]
  started = %t
}`, vmid, vmid, disks, nets, started)
}

// TestAccVMFromISO: a VM from an ISO image: its disk, the image in its drive; imported.
func TestAccVMFromISO(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vms/c1/9303/config"),
		Steps: []resource.TestStep{
			{Config: vmISOCfg(9303, `{ interface = "scsi0", size_gib = 16 }`, `{ bridge = "vmbr0" }`, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.iso", "disk.0.size_gib", "16"),
					testAccVMIs(t, 9303, func(c *vmConfig) error {
						if c.str("ide2") != "local:iso/debian-13.iso,media=cdrom" {
							return fmt.Errorf("the ISO is not in the drive: %v", c.Config)
						}
						return nil
					}),
				)},
			{ResourceName: "tulpar_vm.iso", ImportState: true, ImportStateId: "c1/9303", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"source"}},
		},
	})
}

// TestAccVMResizeAndDisks: disks grown, added (on another storage), removed (detached and destroyed); a disk that
// would shrink stops the plan.
func TestAccVMResizeAndDisks(t *testing.T) {
	net := `{ bridge = "vmbr0" }`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/vms/c1/9305/config"),
		Steps: []resource.TestStep{
			{Config: vmISOCfg(9305, `{ interface = "scsi0", size_gib = 16 }`, net, false)},
			{Config: vmISOCfg(9305, `{ interface = "scsi0", size_gib = 20 }, { interface = "scsi1", size_gib = 10, storage = "local-lvm" }`, net, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.iso", "disk.0.size_gib", "20"),
					resource.TestCheckResourceAttr("tulpar_vm.iso", "disk.1.storage", "local-lvm"),
				)},
			{Config: vmISOCfg(9305, `{ interface = "scsi0", size_gib = 20 }`, net, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.iso", "disk.#", "1"),
					testAccVMIs(t, 9305, func(c *vmConfig) error {
						for k := range c.Config {
							if k == "scsi1" || len(k) > 6 && k[:6] == "unused" {
								return fmt.Errorf("%s is left: %v", k, c.Config)
							}
						}
						return nil
					}),
				)},
			{Config: vmISOCfg(9305, `{ interface = "scsi0", size_gib = 10 }`, net, false), PlanOnly: true,
				ExpectError: says("A disk does not shrink")},
		},
	})
}

// TestAccVMNetworks: adapters added with their settings, changed, removed from the end.
func TestAccVMNetworks(t *testing.T) {
	disk := `{ interface = "scsi0", size_gib = 16 }`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: vmISOCfg(9306, disk, `{ bridge = "vmbr0" }`, false)},
			{Config: vmISOCfg(9306, disk, `{ bridge = "vmbr0", vlan = 100 }, { bridge = "vmbr0", firewall = true, mtu = 1450 }`, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.iso", "network.#", "2"),
					resource.TestCheckResourceAttr("tulpar_vm.iso", "network.0.vlan", "100"),
					resource.TestCheckResourceAttr("tulpar_vm.iso", "network.1.firewall", "true"),
					resource.TestCheckResourceAttrSet("tulpar_vm.iso", "network.1.mac"),
				)},
			{Config: vmISOCfg(9306, disk, `{ bridge = "vmbr0" }`, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_vm.iso", "network.#", "1"),
					resource.TestCheckNoResourceAttr("tulpar_vm.iso", "network.0.vlan"),
				)},
		},
	})
}

// TestAccVMStartedToggle: started and stopped as the configuration says.
func TestAccVMStartedToggle(t *testing.T) {
	disk, net := `{ interface = "scsi0", size_gib = 16 }`, `{ bridge = "vmbr0" }`
	status := func(want string) resource.TestCheckFunc {
		return testAccVMIs(t, 9307, func(c *vmConfig) error {
			if c.Guest.Status != want {
				return fmt.Errorf("the VM is %s, not %s", c.Guest.Status, want)
			}
			return nil
		})
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: vmISOCfg(9307, disk, net, true), Check: status("running")},
			{Config: vmISOCfg(9307, disk, net, false), Check: status("stopped")},
			{Config: vmISOCfg(9307, disk, net, true), Check: status("running")},
		},
	})
}

// TestAccVMChangedInConsole: a VM changed in the console between plan and apply — the apply stops with «plan again»
// and changes nothing; the next plan shows the change.
func TestAccVMChangedInConsole(t *testing.T) {
	cfg := func(memory int) string {
		return fmt.Sprintf(`
resource "tulpar_vm" "iso" {
  cluster = "c1"
  vmid    = 9304
  node    = "evi01"
  name    = "acc-console"
  source  = { iso = { storage = "ceph-vm" } }
  memory  = %d
  network = [{ bridge = "vmbr0" }]
  started = false
}`, memory)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg(2048)},
			{Config: cfg(4096), ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "PATCH", path: "/vms/c1/9304/config/options",
						body: map[string]any{"description": "by hand"}}}}},
			{PreConfig: func() {
				if c := testAccVMConfig(t, 9304); c.str("memory") != "2048" {
					t.Fatalf("the refused apply changed the memory: %v", c.Config)
				}
			}, Config: cfg(4096), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: cfg(4096), Check: resource.TestCheckResourceAttr("tulpar_vm.iso", "memory", "4096")},
		},
	})
}

// TestAccVMDisappears: a VM deleted outside Terraform: the plan makes it again.
func TestAccVMDisappears(t *testing.T) {
	cfg := vmISOCfg(9308, `{ interface = "scsi0", size_gib = 8 }`, `{ bridge = "vmbr0" }`, false)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{PreConfig: func() { testAccVMGone(t, 9308) }, Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: cfg, Check: resource.TestCheckResourceAttr("tulpar_vm.iso", "disk.0.size_gib", "8")},
		},
	})
}
