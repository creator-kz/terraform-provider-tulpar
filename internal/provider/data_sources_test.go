// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccDataSources(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
data "tulpar_sites" "all" {}
data "tulpar_clusters" "all" {}
data "tulpar_nodes" "c1" { cluster = "c1" }
data "tulpar_storages" "local" { cluster = "c1" }
data "tulpar_storage_content" "images" {
  cluster = "c1"
  node    = "evi01"
  storage = "local"
  content = "import"
}
data "tulpar_vms" "templates" {
  cluster  = "c1"
  template = true
}
data "tulpar_vm" "tpl" {
  cluster = "c1"
  name    = "tpl-debian-13"
}
data "tulpar_networks" "all" {}
data "tulpar_roles" "all" {}
data "tulpar_privileges" "all" {}
data "tulpar_licence" "site" {}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("data.tulpar_sites.all", "sites.0.id"),
				resource.TestCheckResourceAttrSet("data.tulpar_clusters.all", "clusters.1.id"),
				resource.TestCheckResourceAttr("data.tulpar_nodes.c1", "nodes.#", "4"),
				resource.TestCheckResourceAttr("data.tulpar_nodes.c1", "nodes.0.cluster", "c1"),
				resource.TestCheckResourceAttr("data.tulpar_storage_content.images", "files.#", "1"),
				resource.TestCheckResourceAttr("data.tulpar_storage_content.images", "files.0.volid",
					"local:import/noble-server-cloudimg-amd64.qcow2"),
				resource.TestCheckResourceAttr("data.tulpar_vms.templates", "vms.#", "1"),
				resource.TestCheckResourceAttr("data.tulpar_vms.templates", "vms.0.name", "tpl-debian-13"),
				resource.TestCheckResourceAttr("data.tulpar_vm.tpl", "vmid", "9000"),
				resource.TestCheckResourceAttr("data.tulpar_vm.tpl", "template", "true"),
				resource.TestCheckResourceAttrSet("data.tulpar_roles.all", "roles.0.name"),
				resource.TestCheckResourceAttrSet("data.tulpar_privileges.all", "privileges.0.id"),
				resource.TestCheckResourceAttrSet("data.tulpar_licence.site", "mode"),
			),
		}},
	})
}
