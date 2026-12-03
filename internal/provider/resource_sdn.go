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

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// sdnIDRE is EVI's id of a zone or a VNet: up to 8 lower-case Latin letters and digits, a letter first.
var sdnIDRE = regexp.MustCompile(`^[a-z][a-z0-9]{0,7}$`)

// sdnObject is an object of a cluster's SDN as the API shows it: its values as they will be once applied (the change
// waiting over the current ones), whether a change of it waits to be applied, its ETag.
type sdnObject struct {
	row     map[string]any
	pending bool
	etag    string
}

// sdnFind reads a cluster's SDN (GET /sdn/{cluster}) and finds an object of kind zones, vnets or subnets; nil — none
// (or one whose deletion waits to be applied).
func sdnFind(ctx context.Context, c *client.Client, cluster, kind string, match func(map[string]any) bool) (*sdnObject, error) {
	resp, err := c.Do(ctx, client.Request{Path: "/sdn/" + url.PathEscape(cluster)})
	if err != nil {
		return nil, err
	}
	var st struct {
		Zones   []map[string]any `json:"zones"`
		VNets   []map[string]any `json:"vnets"`
		Subnets []map[string]any `json:"subnets"`
	}
	if err := resp.JSON(&st); err != nil {
		return nil, err
	}
	rows := map[string][]map[string]any{"zones": st.Zones, "vnets": st.VNets, "subnets": st.Subnets}[kind]
	for _, r := range rows {
		if !match(r) {
			continue
		}
		state, _ := r["pending_state"].(string)
		if state == "deleted" {
			return nil, nil
		}
		merged := map[string]any{}
		for k, v := range r {
			merged[k] = v
		}
		if p, ok := r["pending"].(map[string]any); ok {
			for k, v := range p {
				merged[k] = v
			}
		}
		etag, _ := r["etag"].(string)
		return &sdnObject{row: merged, pending: state != "", etag: etag}, nil
	}
	return nil, nil
}

// asString is a value of EVI's as text (EVI gives numbers as numbers or as text).
func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	}
	return fmt.Sprint(v)
}

// asInt64 is a number of EVI's, null when it has none.
func asInt64(v any) types.Int64 {
	if n, err := strconv.ParseInt(strings.TrimSpace(asString(v)), 10, 64); err == nil {
		return types.Int64Value(n)
	}
	return types.Int64Null()
}

// asList is a list of EVI's: a list, or text separated by commas.
func asList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(asString(e)); s != "" {
				out = append(out, s)
			}
		}
	default:
		for _, s := range strings.Split(asString(v), ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// setOrNull is a set of strings, null when empty.
func setOrNull(ctx context.Context, in []string, diags *diag.Diagnostics) types.Set {
	if len(in) == 0 {
		return types.SetNull(types.StringType)
	}
	return setOfStrings(ctx, in, diags)
}

// settled plans `pending` false: a change of the object waiting in its cluster (an apply that failed, the console's
// change not applied yet) is applied by the next apply.
type settled struct{}

func (settled) Description(context.Context) string {
	return "planned false: the next apply applies a change waiting in the cluster"
}
func (s settled) MarkdownDescription(ctx context.Context) string { return s.Description(ctx) }
func (settled) PlanModifyBool(_ context.Context, _ planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	resp.PlanValue = types.BoolValue(false)
}

var pendingAttr = schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{settled{}},
	MarkdownDescription: "A change of the object waits to be applied in its cluster (an apply that failed, or one " +
		"made in the console and not applied): the next apply applies it — and with it every change waiting in the " +
		"cluster, as SDN's apply does."}

// sdnChange makes a change of a cluster's SDN and applies it, one apply of the cluster at a time in the provider.
func sdnChange(ctx context.Context, c *client.Client, cluster string, diags *diag.Diagnostics, what string,
	req client.Request) {
	release, err := hold(ctx, "cluster:"+cluster)
	if err != nil {
		diags.AddError(what, err.Error())
		return
	}
	defer release()
	if _, _, err := c.Change(ctx, req); err != nil {
		if req.Method == "DELETE" && client.IsNotFound(err) {
			return
		}
		fail(diags, what, err)
		return
	}
	sdnApply(ctx, c, cluster, diags)
}

func sdnPath(cluster string, parts ...string) string {
	p := "/sdn/" + url.PathEscape(cluster)
	for _, s := range parts {
		p += "/" + url.PathEscape(s)
	}
	return p
}
