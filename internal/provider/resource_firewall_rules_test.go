// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

const fwCluster = `
resource "tulpar_firewall_security_group" "web" {
  cluster = "c1"
  name    = "accweb"
  comment = "web servers"
}
resource "tulpar_firewall_alias" "dns" {
  cluster = "c1"
  name    = "accdns"
  cidr    = "10.0.0.53"
}
resource "tulpar_firewall_rules" "c1" {
  scope   = "cluster"
  cluster = "c1"
  rule = [
    { type = "in", action = "ACCEPT", proto = "tcp", dport = "22", comment = "ssh" },
    { type = "group", group = tulpar_firewall_security_group.web.name },
    { type = "out", action = "DROP", log = "info", enable = false },
  ]
}
`

const fwClusterReordered = `
resource "tulpar_firewall_security_group" "web" {
  cluster = "c1"
  name    = "accweb"
  comment = "web servers"
}
resource "tulpar_firewall_alias" "dns" {
  cluster = "c1"
  name    = "accdns"
  cidr    = "10.0.0.54"
  comment = "resolver"
}
resource "tulpar_firewall_rules" "c1" {
  scope   = "cluster"
  cluster = "c1"
  rule = [
    { type = "group", group = tulpar_firewall_security_group.web.name },
    { type = "in", action = "ACCEPT", proto = "udp", dport = "53", source = tulpar_firewall_alias.dns.name },
    { type = "in", action = "ACCEPT", proto = "tcp", dport = "22", comment = "ssh" },
  ]
}
`

// TestAccFirewallRulesCluster: the cluster's list is the configuration's — written whole, reordered in one update, a
// rule added in the console shows as a change and goes at the next apply.
func TestAccFirewallRulesCluster(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: fwCluster, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "id", "cluster/c1"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.#", "3"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.1.group", "accweb"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.2.log", "info"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.2.enable", "false"),
				resource.TestCheckResourceAttrSet("tulpar_firewall_rules.c1", "platform"),
			)},
			{ResourceName: "tulpar_firewall_rules.c1", ImportState: true, ImportStateId: "cluster/c1",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_security_group.web", ImportState: true, ImportStateId: "c1/accweb",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_alias.dns", ImportState: true, ImportStateId: "c1/accdns",
				ImportStateVerify: true},
			{Config: fwClusterReordered,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tulpar_firewall_rules.c1", plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.#", "3"),
					resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.0.type", "group"),
					resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.1.source", "accdns"),
					resource.TestCheckResourceAttr("tulpar_firewall_alias.dns", "cidr", "10.0.0.54"),
				)},
			{ // a rule added in the console shows as a change …
				PreConfig: func() {
					testAccCall(t, "POST", "/firewall/c1/rules", nil, map[string]any{"type": "in", "action": "ACCEPT",
						"proto": "tcp", "dport": "8080", "comment": "by hand"})
				},
				Config: fwClusterReordered, PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{ // … and the next apply puts the list back
				Config: fwClusterReordered,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.#", "3"),
					resource.TestCheckResourceAttr("tulpar_firewall_rules.c1", "rule.2.dport", "22"),
				)},
		},
	})
}

func TestAccFirewallRulesEveryScope(t *testing.T) {
	cfg := `
resource "tulpar_firewall_security_group" "db" {
  cluster = "c1"
  name    = "accdb"
}
resource "tulpar_firewall_rules" "db" {
  scope   = "group"
  cluster = "c1"
  group   = tulpar_firewall_security_group.db.name
  rule    = [{ type = "in", action = "ACCEPT", proto = "tcp", dport = "5432" }]
}
resource "tulpar_firewall_rules" "node" {
  scope = "node"
  node  = "evi01"
  rule  = [{ type = "in", action = "ACCEPT", proto = "tcp", dport = "9100", comment = "node exporter" }]
}
resource "tulpar_firewall_rules" "vm" {
  scope   = "vm"
  cluster = "c1"
  vmid    = 101
  rule    = [{ type = "in", action = "ACCEPT", proto = "tcp", dport = "443", iface = "net0" }]
}
resource "tulpar_firewall_rules" "ct" {
  scope   = "container"
  cluster = "c1"
  vmid    = 103
  rule    = [{ type = "in", action = "DROP", proto = "tcp", dport = "25" }]
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_rules.db", "id", "group/c1/accdb"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.node", "id", "node/evi01"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.vm", "id", "vm/c1/101"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.ct", "id", "container/c1/103"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.vm", "rule.0.iface", "net0"),
				resource.TestCheckNoResourceAttr("tulpar_firewall_rules.vm", "platform"),
			)},
			{ResourceName: "tulpar_firewall_rules.vm", ImportState: true, ImportStateId: "vm/c1/101",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_rules.db", ImportState: true, ImportStateId: "group/c1/accdb",
				ImportStateVerify: true},
			{ResourceName: "tulpar_firewall_rules.ct", ImportState: true, ImportStateId: "container/c1/103",
				ImportStateVerify: true},
		},
	})
}

// TestAccFirewallRulesStaleList: a list changed between plan and apply is not overwritten — the apply says to plan
// again; the next plan shows the change and the apply after it puts the configuration's list.
func TestAccFirewallRulesStaleList(t *testing.T) {
	one := `{ type = "in", action = "ACCEPT", proto = "tcp", dport = "22" }`
	cfg := func(rules string) string {
		return fmt.Sprintf(`
resource "tulpar_firewall_rules" "n" {
  scope = "node"
  node  = "evi01"
  rule  = [%s]
}`, rules)
	}
	two := cfg(one + `, { type = "in", action = "ACCEPT", proto = "tcp", dport = "443" }`)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg(one)},
			{Config: two, ExpectError: staleSays,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changedBetween{t: t, method: "POST", path: "/nodes/evi01/firewall/rules",
						body: map[string]any{"type": "in", "action": "ACCEPT", "proto": "tcp", "dport": "8080"}}}}},
			{Config: two, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("tulpar_firewall_rules.n", "rule.#", "2"),
				resource.TestCheckResourceAttr("tulpar_firewall_rules.n", "rule.1.dport", "443"),
			)},
		},
	})
}

// TestAccFirewallRulesChecksAtPlan: what the API would refuse, or keep otherwise than written, fails at plan.
func TestAccFirewallRulesChecksAtPlan(t *testing.T) {
	bad := []struct{ body, says string }{
		{`scope = "vm"
  cluster = "c1"
  rule = []`, "Scope vm needs vmid"},
		{`scope = "cluster"
  cluster = "c1"
  node = "evi01"
  rule = []`, "Scope cluster takes no node"},
		{`scope = "node"
  node = "evi01"
  platform = true
  rule = []`, "stands first in a cluster's rules only"},
		{`scope = "cluster"
  cluster = "c1"
  platform = false
  rule = []`, "false is the same as leaving it out"},
		{`scope = "cluster"
  cluster = "c1"
  rule = [{ type = "group", group = "web", action = "ACCEPT" }]`, "A group rule has no action"},
		{`scope = "cluster"
  cluster = "c1"
  rule = [{ type = "group", group = "web", dport = "22" }]`, "A group rule takes group, iface, comment and enable"},
		{`scope = "cluster"
  cluster = "c1"
  rule = [{ type = "in", action = "ACCEPT", dport = "22" }]`, "Set proto (tcp, udp) or macro"},
		{`scope = "group"
  cluster = "c1"
  group = "web"
  rule = [{ type = "group", group = "db" }]`, "A security group's own rules are `in` or `out`"},
		{`scope = "vm"
  cluster = "c1"
  vmid = 101
  rule = [{ type = "forward", action = "ACCEPT" }]`, "`forward` rules are a cluster's and a node's"},
		{`scope = "cluster"
  cluster = "c1"
  rule = [{ type = "in", action = "ACCEPT", log = "nolog" }]`, "value must be one of"},
		{`scope = "cluster"
  cluster = "c1"
  rule = [{ type = "in", action = "ACCEPT", comment = " padded" }]`, "must be one line without spaces at its ends"},
	}
	var steps []resource.TestStep
	for _, b := range bad {
		steps = append(steps, resource.TestStep{PlanOnly: true, ExpectError: says(b.says),
			Config: "resource \"tulpar_firewall_rules\" \"x\" {\n  " + b.body + "\n}\n"})
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
}

// says matches a phrase in Terraform's output, which wraps long lines.
func says(phrase string) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(phrase), " ", `\s+`))
}

func TestParsePlace(t *testing.T) {
	good := map[string]fwPlace{
		"cluster/c1":       {Scope: "cluster", Cluster: "c1"},
		"group/c1/web":     {Scope: "group", Cluster: "c1", Group: "web"},
		"node/evi01":       {Scope: "node", Node: "evi01"},
		"vm/c1/101":        {Scope: "vm", Cluster: "c1", VMID: 101},
		"container/c1/200": {Scope: "container", Cluster: "c1", VMID: 200},
	}
	for id, want := range good {
		got, rest, err := parsePlace(id)
		if err != nil || len(rest) != 0 || got != want || got.id() != id {
			t.Errorf("%s: %+v %v %v", id, got, rest, err)
		}
	}
	if got, rest, err := parsePlace("vm/c1/101/ipfilter-net0"); err != nil || got.VMID != 101 ||
		len(rest) != 1 || rest[0] != "ipfilter-net0" {
		t.Errorf("rest: %+v %v %v", got, rest, err)
	}
	for _, id := range []string{"", "cluster", "cluster/", "vm/c1/x", "vm/c1/0", "group/c1", "host/h1", "node//x"} {
		if _, _, err := parsePlace(id); err == nil {
			t.Errorf("%q: no error", id)
		}
	}
	if b := (fwPlace{Scope: "vm", Cluster: "c 1", VMID: 7}).base(); b != "/vms/c%201/7/firewall" {
		t.Errorf("base %s", b)
	}
}

func TestOneLine(t *testing.T) {
	for _, s := range []string{"", "a", "web servers", "веб-серверы  и БД"} {
		if !oneLineRE.MatchString(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{" a", "a ", "a\nb", "a\tb", "\x7f"} {
		if oneLineRE.MatchString(s) {
			t.Errorf("%q taken", s)
		}
	}
}

// TestAStaleObjectSaysPlanAgain: a 412 of the API (the object changed between plan and apply) tells to plan again.
func TestAStaleObjectSaysPlanAgain(t *testing.T) {
	var d diag.Diagnostics
	fail(&d, "Cannot write the rules", &client.APIError{Method: "PUT", Path: "/firewall/c1/rules", Status: 412,
		Code: "precondition-failed", Title: "changed"})
	if !d.HasError() || !strings.Contains(d[0].Summary(), "changed since it was read") ||
		!strings.Contains(d[0].Detail(), "Run plan again") {
		t.Fatalf("%v", d)
	}
}
