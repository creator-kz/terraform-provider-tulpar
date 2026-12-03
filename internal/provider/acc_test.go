// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// The acceptance tests (TF_ACC=1) run against a Tulpar API named by the environment: tests/iac/fake_site.py of
// Tulpar here, the API over pve-sim in Tulpar's lab (tests/integration/evi/test_iac_evi.py).
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"tulpar": providerserver.NewProtocol6WithError(New("test")()),
}

func testAccPreCheck(t *testing.T) {
	t.Helper()
	for _, k := range []string{"TULPAR_API", "TULPAR_APP", "TULPAR_SECRET"} {
		if os.Getenv(k) == "" {
			t.Fatalf("%s must be set for acceptance tests (Tulpar's tests/iac/fake_site.py writes env.sh)", k)
		}
	}
}
