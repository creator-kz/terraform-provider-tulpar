// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccCompleteExample: examples/complete as a user runs it — applied, planned again without changes (the
// framework's own plan after the apply), destroyed. The example names its provider creator-kz/tulpar.
func TestAccCompleteExample(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "creator-kz")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: testAccGone(t, "/pools/c1/shop", "/firewall/c1/groups/shopweb", "/backup/policies/shop-nightly",
			"/backup/targets/shop-usb", "/backup/repositories/shop-bk", "/cm/ansible/schedules/shop-nightly",
			"/cm/ansible/templates/shop-baseline", "/cm/ansible/projects/shop", "/cm/ansible/inventories/shop",
			"/cm/ansible/credentials/shop-deploy"),
		Steps: []resource.TestStep{{
			ConfigDirectory: config.StaticDirectory("../../examples/complete"),
			ConfigVariables: config.Variables{
				"cluster":            config.StringVariable("c1"),
				"node":               config.StringVariable("evi01"),
				"storage":            config.StringVariable("ceph-vm"),
				"image":              config.StringVariable("local:import/noble-server-cloudimg-amd64.qcow2"),
				"container_template": config.StringVariable("local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst"),
				"ssh_key":            config.StringVariable(accKey),
				"backup":             config.BoolVariable(true), // the fake site has the own backup
				"cm":                 config.BoolVariable(true), // and the configuration management (1.35)
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_vm.web.0", "name", "shop-web-1"),
				resource.TestCheckResourceAttr("tulpar_vm.web.1", "cloud_init.ip.0.address", "10.77.0.12/24"),
				resource.TestCheckResourceAttr("tulpar_container.cache", "network.ip", "10.77.0.20/24"),
				resource.TestCheckResourceAttr("tulpar_drs_rule.web_apart", "guests.#", "2"),
				resource.TestCheckResourceAttr("tulpar_ha.web", "state", "started"),
				resource.TestCheckResourceAttr("tulpar_sdn_subnet.shop", "gateway", "10.77.0.1"),
				resource.TestCheckResourceAttr("tulpar_backup_policy.shop.0", "guests.tags.0", "shop"),
				resource.TestCheckResourceAttr("tulpar_backup_policy.shop.0", "to", "shop-usb"),
				resource.TestCheckResourceAttr("tulpar_ansible_inventory.shop.0", "vm_tags.0", "shop"),
				resource.TestCheckResourceAttr("tulpar_ansible_schedule.shop.0", "template", "shop-baseline"),
				resource.TestCheckResourceAttrSet("tulpar_ansible_credential.shop.0", "public_key"),
			),
		}},
	})
}
