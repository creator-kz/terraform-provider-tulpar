// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccStorageFileFromURL: a file the node downloads; imported; deleted outside — downloaded again.
func TestAccStorageFileFromURL(t *testing.T) {
	cfg := `
resource "tulpar_storage_file" "iso" {
  cluster = "c1"
  node    = "evi01"
  storage = "local"
  content = "iso"
  url     = "https://203.0.113.10/images/acc-netinst.iso"
}`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_storage_file.iso", "id", "c1/evi01/local/iso/acc-netinst.iso"),
				resource.TestCheckResourceAttr("tulpar_storage_file.iso", "volid", "local:iso/acc-netinst.iso"),
				resource.TestCheckResourceAttr("tulpar_storage_file.iso", "filename", "acc-netinst.iso"),
			)},
			{ResourceName: "tulpar_storage_file.iso", ImportState: true,
				ImportStateId: "c1/evi01/local/iso/acc-netinst.iso", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"url"}},
			{PreConfig: func() {
				testAccCall(t, "POST", "/storages/c1/evi01/local/content/delete", nil,
					map[string]any{"volid": "local:iso/acc-netinst.iso", "confirm": "acc-netinst.iso"})
			}, Config: cfg, Check: resource.TestCheckResourceAttr("tulpar_storage_file.iso", "volid",
				"local:iso/acc-netinst.iso")},
		},
	})
}

// TestAccStorageFileUpload: a local file uploaded through the controller, checked against its checksum first.
func TestAccStorageFileUpload(t *testing.T) {
	file := filepath.Join(t.TempDir(), "acc-tiny.qcow2")
	data := []byte("QFI\xfb a tiny image for the acceptance test")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	cfg := func(checksum string) string {
		return fmt.Sprintf(`
resource "tulpar_storage_file" "up" {
  cluster     = "c1"
  node        = "evi01"
  storage     = "local"
  content     = "import"
  source_file = %q
  checksum    = %q
}`, file, checksum)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg(hex.EncodeToString(make([]byte, 32))), ExpectError: says("has SHA-256")},
			{Config: cfg(hex.EncodeToString(sum[:])), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_storage_file.up", "volid", "local:import/acc-tiny.qcow2"),
				resource.TestCheckResourceAttr("tulpar_storage_file.up", "filename", "acc-tiny.qcow2"),
			)},
		},
	})
}
