// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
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

// testAccClient is a client of the API the acceptance tests run against (to change things behind Terraform's back).
func testAccClient(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.New(client.Config{Endpoint: os.Getenv("TULPAR_API"), App: os.Getenv("TULPAR_APP"),
		Secret: os.Getenv("TULPAR_SECRET"), CAFile: os.Getenv("TULPAR_CA"), Retries: 3})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// testAccCall makes a call of the API (a deletion or a change made outside Terraform) and fails the test on error.
func testAccCall(t *testing.T, method, path string, query url.Values, body any) {
	t.Helper()
	if _, _, err := testAccClient(t).Change(context.Background(),
		client.Request{Method: method, Path: path, Query: query, Body: body}); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

// testAccGone checks after destroy that a path answers 404.
func testAccGone(t *testing.T, paths ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, p := range paths {
			_, err := testAccClient(t).Do(context.Background(), client.Request{Path: p})
			if !client.IsNotFound(err) {
				return fmt.Errorf("%s is still there after destroy (%v)", p, err)
			}
		}
		return nil
	}
}

// testAccGet reads a path of the API into out and fails the test on error.
func testAccGet(t *testing.T, path string, out any) {
	t.Helper()
	resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: path})
	if err == nil {
		err = resp.JSON(out)
	}
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

// testAccGetStatus reads a path of the API into out → 200, or 404 when the object is not there (out untouched).
func testAccGetStatus(t *testing.T, path string, out any) int {
	t.Helper()
	resp, err := testAccClient(t).Do(context.Background(), client.Request{Path: path})
	if client.IsNotFound(err) {
		return 404
	}
	if err == nil {
		err = resp.JSON(out)
	}
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return 200
}

func regexpMust(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// changedBetween changes an object through the API after Terraform's plan and before its apply (a PreApply plan
// check): the apply then carries an ETag that is no longer the object's.
type changedBetween struct {
	t            *testing.T
	method, path string
	body         any
}

func (c changedBetween) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	testAccCall(c.t, c.method, c.path, nil, c.body)
}

// staleSays is what a change refused for a stale ETag says.
var staleSays = regexp.MustCompile(`changed since it was read`)
