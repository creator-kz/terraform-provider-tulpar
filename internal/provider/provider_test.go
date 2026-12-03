// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func TestProviderSchemaValid(t *testing.T) {
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("%s: %s", d.Summary, d.Detail)
	}
	for _, name := range []string{"tulpar_sites", "tulpar_clusters", "tulpar_nodes", "tulpar_storages",
		"tulpar_storage_content", "tulpar_vms", "tulpar_containers", "tulpar_vm", "tulpar_networks", "tulpar_roles",
		"tulpar_privileges", "tulpar_licence"} {
		if _, ok := resp.DataSourceSchemas[name]; !ok {
			t.Errorf("no data source %s", name)
		}
	}
	if resp.Provider.Block.Attributes == nil {
		t.Fatal("no provider settings")
	}
	for _, a := range resp.Provider.Block.Attributes {
		if a.Name == "secret" && !a.Sensitive {
			t.Error("the secret is sensitive")
		}
	}
}

func TestASettingBeatsItsEnvironmentVariable(t *testing.T) {
	t.Setenv("TULPAR_APP", "from-env")
	if got := pick(types.StringValue("given"), "TULPAR_APP"); got != "given" {
		t.Fatal(got)
	}
	if got := pick(types.StringNull(), "TULPAR_APP"); got != "from-env" {
		t.Fatal(got)
	}
	if got := pick(types.StringValue(""), "TULPAR_APP"); got != "from-env" {
		t.Fatal(got)
	}
}
