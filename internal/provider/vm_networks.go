// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
)

// nicSpec is an adapter as the API takes it; all — every setting (a new adapter), else only those that differ from
// had (null removes a setting).
func nicSpec(want, had netModel, all bool) map[string]any {
	out := map[string]any{}
	set := func(k string, differs bool, v any) {
		if all || differs {
			out[k] = v
		}
	}
	set("bridge", want.Bridge.ValueString() != had.Bridge.ValueString(), want.Bridge.ValueString())
	if !want.Model.IsUnknown() && !want.Model.IsNull() {
		set("model", want.Model.ValueString() != had.Model.ValueString(), want.Model.ValueString())
	}
	if !want.MAC.IsUnknown() && !want.MAC.IsNull() {
		set("mac", want.MAC.ValueString() != had.MAC.ValueString(), want.MAC.ValueString())
	}
	nullable := func(k string, wNull, hNull bool, w, h any) {
		switch {
		case all:
			if !wNull {
				out[k] = w
			}
		case wNull && !hNull:
			out[k] = nil // removes the setting
		case !wNull && (hNull || w != h):
			out[k] = w
		}
	}
	nullable("vlan", want.VLAN.IsNull(), had.VLAN.IsNull(), want.VLAN.ValueInt64(), had.VLAN.ValueInt64())
	nullable("mtu", want.MTU.IsNull(), had.MTU.IsNull(), want.MTU.ValueInt64(), had.MTU.ValueInt64())
	nullable("rate", want.Rate.IsNull(), had.Rate.IsNull(), want.Rate.ValueFloat64(), had.Rate.ValueFloat64())
	if !want.Firewall.IsUnknown() && !want.Firewall.IsNull() {
		set("firewall", want.Firewall.ValueBool() != had.Firewall.ValueBool(), want.Firewall.ValueBool())
	}
	if !want.LinkDown.IsUnknown() && !want.LinkDown.IsNull() {
		set("link_down", want.LinkDown.ValueBool() != had.LinkDown.ValueBool(), want.LinkDown.ValueBool())
	}
	return out
}

// networks makes the VM's adapters the wanted ones, in order: network[i] is the i-th adapter (net0, net1, …); one
// past the list's end is removed.
func (v *vmCalls) networks(ctx context.Context, keys []string, have, want []netModel) error {
	for i, w := range want {
		if i < len(have) {
			if spec := nicSpec(w, have[i], false); len(spec) > 0 {
				if _, err := v.config(ctx, "PATCH", "/nics/"+keys[i], spec); err != nil {
					return fmt.Errorf("adapter %s: %w", keys[i], err)
				}
			}
			continue
		}
		if _, err := v.config(ctx, "POST", "/nics", nicSpec(w, netModel{}, true)); err != nil {
			return fmt.Errorf("adapter %d: %w", i, err)
		}
	}
	for i := len(have) - 1; i >= len(want); i-- {
		if _, err := v.config(ctx, "DELETE", "/nics/"+keys[i], nil); err != nil {
			return fmt.Errorf("adapter %s: %w", keys[i], err)
		}
	}
	return nil
}
