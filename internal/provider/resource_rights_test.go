// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// attrOf is an attribute of a resource in the state (for a step that changes it behind Terraform's back).
func attrOf(s *terraform.State, name, key string) string {
	if rs, ok := s.RootModule().Resources[name]; ok {
		return rs.Primary.Attributes[key]
	}
	return ""
}

func TestAccFolder(t *testing.T) {
	var id string
	cfg := func(name string) string {
		return fmt.Sprintf(`
resource "tulpar_folder" "top" { name = "acc-top" }
resource "tulpar_folder" "sub" {
  name      = %q
  parent_id = tulpar_folder.top.id
}`, name)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("acc-sub"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_folder.sub", "path", "acc-top / acc-sub"),
				func(s *terraform.State) error { id = attrOf(s, "tulpar_folder.sub", "id"); return nil },
			)},
			{ResourceName: "tulpar_folder.sub", ImportState: true, ImportStateVerify: true},
			{Config: cfg("acc-renamed"), Check: resource.TestCheckResourceAttr("tulpar_folder.sub", "path",
				"acc-top / acc-renamed")},
			{PreConfig: func() { testAccCall(t, "DELETE", "/folders/"+id, nil, nil) }, Config: cfg("acc-renamed"),
				Check: resource.TestCheckResourceAttr("tulpar_folder.sub", "name", "acc-renamed")},
		},
	})
}

func TestAccTagColourCase(t *testing.T) {
	cfg := func(c string) string {
		return fmt.Sprintf(`resource "tulpar_tag" "web" {
  name  = "acc-web"
  color = %q
}`, c)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("#2980b9"), Check: resource.TestCheckResourceAttr("tulpar_tag.web", "color", "#2980b9")},
			{ResourceName: "tulpar_tag.web", ImportState: true, ImportStateId: "acc-web", ImportStateVerify: true},
			{Config: cfg("#e74c3c"), Check: resource.TestCheckResourceAttr("tulpar_tag.web", "color", "#e74c3c")},
			{Config: cfg("#E74C3C"), ExpectError: regexpMust("#rrggbb in lower case")},
			{PreConfig: func() { testAccCall(t, "DELETE", "/tags/acc-web", nil, nil) }, Config: cfg("#e74c3c"),
				Check: resource.TestCheckResourceAttr("tulpar_tag.web", "color", "#e74c3c")},
		},
	})
}

func TestAccRoleAndBinding(t *testing.T) {
	cfg := func(privs, scope string) string {
		return fmt.Sprintf(`
resource "tulpar_role" "ops" {
  name       = "AccOps"
  title      = "Acceptance operators"
  privileges = [%s]
}
resource "tulpar_binding" "ops" {
  subject = "user:acc@pve"
  role    = tulpar_role.ops.name
  scope   = %q
}`, privs, scope)
	}
	var first string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/roles/AccOps"),
		Steps: []resource.TestStep{
			{Config: cfg(`"vm.read", "vm.power.start"`, "/cluster/c1"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_role.ops", "privileges.#", "2"),
				resource.TestMatchResourceAttr("tulpar_binding.ops", "id", regexpMust(`^b-[0-9a-f]{16}$`)),
				func(s *terraform.State) error { first = attrOf(s, "tulpar_binding.ops", "id"); return nil },
			)},
			{ResourceName: "tulpar_role.ops", ImportState: true, ImportStateId: "AccOps", ImportStateVerify: true},
			{ResourceName: "tulpar_binding.ops", ImportState: true, ImportStateVerify: true},
			{Config: cfg(`"vm.read", "vm.power"`, "/cluster/c2"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_role.ops", "privileges.#", "2"),
				func(s *terraform.State) error {
					if attrOf(s, "tulpar_binding.ops", "id") == first {
						return fmt.Errorf("a binding in another scope is a new binding")
					}
					return nil
				},
			)},
		},
	})
}

func TestAccAppSecretRotation(t *testing.T) {
	var secret string
	cfg := func(rotation, title string) string {
		return fmt.Sprintf(`
resource "tulpar_app" "ci" {
  name            = "acc-ci"
  title           = %q
  allow           = ["10.20.0.0/16"]
  secret_rotation = %q
}`, title, rotation)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccGone(t, "/apps/acc-ci"),
		Steps: []resource.TestStep{
			{Config: cfg("1", "CI"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("tulpar_app.ci", "secret"),
				resource.TestCheckResourceAttr("tulpar_app.ci", "allow.#", "1"),
				func(s *terraform.State) error { secret = attrOf(s, "tulpar_app.ci", "secret"); return nil },
			)},
			{ResourceName: "tulpar_app.ci", ImportState: true, ImportStateId: "acc-ci", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"secret", "secret_rotation"}},
			{Config: cfg("1", "CI pipeline"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_app.ci", "title", "CI pipeline"),
				func(s *terraform.State) error {
					if attrOf(s, "tulpar_app.ci", "secret") != secret {
						return fmt.Errorf("a title changes no secret")
					}
					return nil
				},
			)},
			{Config: cfg("2", "CI pipeline"), Check: func(s *terraform.State) error {
				got := attrOf(s, "tulpar_app.ci", "secret")
				if got == "" || got == secret {
					return fmt.Errorf("the rotation gives a new secret")
				}
				c := testAccClient(t)
				_, err := c.Do(context.Background(), client.Request{Path: "/apps/acc-ci"})
				return err
			}},
		},
	})
}

func TestAccEventSubscription(t *testing.T) {
	cfg := `
resource "tulpar_event_subscription" "hook" {
  url   = "https://hooks.corp/tulpar"
  types = ["vm.*", "task.*"]
}`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("tulpar_event_subscription.hook", "secret"),
				resource.TestCheckResourceAttr("tulpar_event_subscription.hook", "state", "active"),
				resource.TestCheckResourceAttr("tulpar_event_subscription.hook", "types.#", "2"),
			)},
			{ResourceName: "tulpar_event_subscription.hook", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"secret"}},
		},
	})
}
