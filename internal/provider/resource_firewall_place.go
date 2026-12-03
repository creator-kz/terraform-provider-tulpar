// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// fwPlace is where a firewall's object is: a cluster, a security group of it, a node, a VM or a container.
type fwPlace struct {
	Scope   string
	Cluster string
	Group   string
	Node    string
	VMID    int64
}

// base is the API's address of the place's firewall.
func (p fwPlace) base() string {
	switch p.Scope {
	case "group":
		return "/firewall/" + url.PathEscape(p.Cluster) + "/groups/" + url.PathEscape(p.Group)
	case "node":
		return "/nodes/" + url.PathEscape(p.Node) + "/firewall"
	case "vm":
		return fmt.Sprintf("/vms/%s/%d/firewall", url.PathEscape(p.Cluster), p.VMID)
	case "container":
		return fmt.Sprintf("/containers/%s/%d/firewall", url.PathEscape(p.Cluster), p.VMID)
	}
	return "/firewall/" + url.PathEscape(p.Cluster)
}

// id is the place as the resources' ids say it: cluster/c1, group/c1/web, node/evi01, vm/c1/101, container/c1/200.
func (p fwPlace) id() string {
	switch p.Scope {
	case "group":
		return "group/" + p.Cluster + "/" + p.Group
	case "node":
		return "node/" + p.Node
	case "vm", "container":
		return fmt.Sprintf("%s/%s/%d", p.Scope, p.Cluster, p.VMID)
	}
	return "cluster/" + p.Cluster
}

// parsePlace reads an id that starts with a place; rest is what follows the place.
func parsePlace(id string) (p fwPlace, rest []string, err error) {
	parts := strings.Split(id, "/")
	for _, s := range parts {
		if s == "" {
			return fwPlace{}, nil, badPlace(id)
		}
	}
	switch {
	case len(parts) >= 2 && parts[0] == "cluster":
		return fwPlace{Scope: "cluster", Cluster: parts[1]}, parts[2:], nil
	case len(parts) >= 3 && parts[0] == "group":
		return fwPlace{Scope: "group", Cluster: parts[1], Group: parts[2]}, parts[3:], nil
	case len(parts) >= 2 && parts[0] == "node":
		return fwPlace{Scope: "node", Node: parts[1]}, parts[2:], nil
	case len(parts) >= 3 && (parts[0] == "vm" || parts[0] == "container"):
		n, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || n <= 0 {
			return fwPlace{}, nil, badPlace(id)
		}
		return fwPlace{Scope: parts[0], Cluster: parts[1], VMID: n}, parts[3:], nil
	}
	return fwPlace{}, nil, badPlace(id)
}

func badPlace(id string) error {
	return fmt.Errorf("the id %q: cluster/<cluster>, group/<cluster>/<group>, node/<node>, vm/<cluster>/<vmid> or "+
		"container/<cluster>/<vmid> is expected", id)
}

// scopeTakes is what says where an object of the scope is, besides the scope.
func scopeTakes(scope string) []string {
	switch scope {
	case "group":
		return []string{"cluster", "group"}
	case "node":
		return []string{"node"}
	case "vm", "container":
		return []string{"cluster", "vmid"}
	}
	return []string{"cluster"}
}

// placeAttrs are the attributes saying where: scope and those of cluster, group, node and vmid its scopes take.
func placeAttrs(scopes []string, desc string) map[string]schema.Attribute {
	rs := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	takes := map[string]bool{}
	for _, s := range scopes {
		for _, k := range scopeTakes(s) {
			takes[k] = true
		}
	}
	attrs := map[string]schema.Attribute{
		"scope": schema.StringAttribute{Required: true, PlanModifiers: rs, MarkdownDescription: desc,
			Validators: []validator.String{stringvalidator.OneOf(scopes...)}},
	}
	if takes["cluster"] {
		attrs["cluster"] = schema.StringAttribute{Optional: true, PlanModifiers: rs,
			MarkdownDescription: "The cluster (every scope but `node`)."}
	}
	if takes["group"] {
		attrs["group"] = schema.StringAttribute{Optional: true, PlanModifiers: rs,
			MarkdownDescription: "The security group (scope `group`)."}
	}
	if takes["node"] {
		attrs["node"] = schema.StringAttribute{Optional: true, PlanModifiers: rs, MarkdownDescription: "The node (scope `node`)."}
	}
	if takes["vmid"] {
		attrs["vmid"] = schema.Int64Attribute{Optional: true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			MarkdownDescription: "The guest (scopes `vm` and `container`)."}
	}
	return attrs
}

// placeIn is a place as a model says it; what a resource has no attribute for stays null.
type placeIn struct {
	Scope, Cluster, Group, Node types.String
	VMID                        types.Int64
}

// check reports at plan what the scope needs and what it does not take (unknown values are checked at apply).
func (in placeIn) check(diags *diag.Diagnostics) {
	if in.Scope.IsNull() || in.Scope.IsUnknown() {
		return
	}
	s := in.Scope.ValueString()
	takes := map[string]bool{}
	for _, k := range scopeTakes(s) {
		takes[k] = true
	}
	given := map[string]attr.Value{"cluster": in.Cluster, "group": in.Group, "node": in.Node, "vmid": in.VMID}
	for _, k := range []string{"cluster", "group", "node", "vmid"} {
		switch v := given[k]; {
		case takes[k] && v.IsNull():
			diags.AddAttributeError(path.Root(k), "Missing "+k, fmt.Sprintf("Scope %s needs %s.", s, k))
		case !takes[k] && !v.IsNull():
			diags.AddAttributeError(path.Root(k), "Not of this scope", fmt.Sprintf("Scope %s takes no %s.", s, k))
		}
	}
}

// resolve is the place, or what it lacks.
func (in placeIn) resolve() (fwPlace, error) {
	p := fwPlace{Scope: in.Scope.ValueString(), Cluster: in.Cluster.ValueString(), Group: in.Group.ValueString(),
		Node: in.Node.ValueString(), VMID: in.VMID.ValueInt64()}
	have := map[string]bool{"cluster": p.Cluster != "", "group": p.Group != "", "node": p.Node != "", "vmid": p.VMID > 0}
	for _, k := range scopeTakes(p.Scope) {
		if !have[k] {
			return p, fmt.Errorf("scope %s needs %s", p.Scope, k)
		}
	}
	return p, nil
}

// setInto writes the place into a state being imported.
func (p fwPlace) setInto(ctx context.Context, set func(context.Context, path.Path, any) diag.Diagnostics) diag.Diagnostics {
	var d diag.Diagnostics
	d.Append(set(ctx, path.Root("scope"), p.Scope)...)
	if p.Cluster != "" {
		d.Append(set(ctx, path.Root("cluster"), p.Cluster)...)
	}
	if p.Group != "" {
		d.Append(set(ctx, path.Root("group"), p.Group)...)
	}
	if p.Node != "" {
		d.Append(set(ctx, path.Root("node"), p.Node)...)
	}
	if p.VMID > 0 {
		d.Append(set(ctx, path.Root("vmid"), p.VMID)...)
	}
	return d
}

// the API's names: a security group's; an IP set's and an alias's
var (
	groupNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,17}$`)
	setNameRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,63}$`)
)

// oneLineRE is free text as the platform keeps it: one line (no control characters), no spaces at its ends — what
// it would change otherwise, Terraform would see as a change after every apply.
var oneLineRE = regexp.MustCompile(`^(?:[^\x00-\x20\x7f](?:[^\x00-\x1f\x7f]*[^\x00-\x20\x7f])?)?$`)

// comment validates a comment: one line of up to 200 characters; nonEmpty — an empty one is left out instead.
func comment(nonEmpty bool) []validator.String {
	v := []validator.String{stringvalidator.UTF8LengthAtMost(200),
		stringvalidator.RegexMatches(oneLineRE, "must be one line without spaces at its ends")}
	if nonEmpty {
		v = append(v, stringvalidator.LengthAtLeast(1))
	}
	return v
}

// truthy is EVI's 0/1 (or "1") or a JSON bool.
func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x == "1" || strings.EqualFold(x, "true")
	}
	return false
}

// onlyTrue lets a flag be true or left out (false is the same as left out, and would read back as left out).
type onlyTrue struct{}

func (onlyTrue) Description(context.Context) string         { return "true or left out" }
func (onlyTrue) MarkdownDescription(context.Context) string { return "`true` or left out" }
func (onlyTrue) ValidateBool(_ context.Context, req validator.BoolRequest, resp *validator.BoolResponse) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && !req.ConfigValue.ValueBool() {
		resp.Diagnostics.AddAttributeError(req.Path, "Leave it out", "false is the same as leaving it out: remove it.")
	}
}

// strOrNull is a string attribute: empty → null.
func strOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}
