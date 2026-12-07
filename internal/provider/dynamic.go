// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// valueOfJSON is a JSON value of the API as Terraform writes it: a string, a number, a bool, a tuple (a list) or an
// object; a JSON null — a null string (a value inside a dynamic object needs a type).
func valueOfJSON(v any) (attr.Value, error) {
	switch x := v.(type) {
	case nil:
		return types.StringNull(), nil
	case string:
		return types.StringValue(x), nil
	case bool:
		return types.BoolValue(x), nil
	case float64:
		return types.NumberValue(big.NewFloat(x)), nil
	case json.Number:
		f, ok := new(big.Float).SetString(x.String())
		if !ok {
			return nil, fmt.Errorf("not a number: %s", x)
		}
		return types.NumberValue(f), nil
	case int:
		return types.NumberValue(big.NewFloat(float64(x))), nil
	case int64:
		return types.NumberValue(big.NewFloat(float64(x))), nil
	case []any:
		elems := make([]attr.Value, 0, len(x))
		typs := make([]attr.Type, 0, len(x))
		for _, e := range x {
			ev, err := valueOfJSON(e)
			if err != nil {
				return nil, err
			}
			elems = append(elems, ev)
			typs = append(typs, ev.Type(nil))
		}
		t, diags := types.TupleValue(typs, elems)
		if diags.HasError() {
			return nil, fmt.Errorf("a list: %s", diags.Errors()[0].Detail())
		}
		return t, nil
	case map[string]any:
		vals := make(map[string]attr.Value, len(x))
		typs := make(map[string]attr.Type, len(x))
		for k, e := range x {
			ev, err := valueOfJSON(e)
			if err != nil {
				return nil, err
			}
			vals[k], typs[k] = ev, ev.Type(nil)
		}
		o, diags := types.ObjectValue(typs, vals)
		if diags.HasError() {
			return nil, fmt.Errorf("an object: %s", diags.Errors()[0].Detail())
		}
		return o, nil
	}
	return nil, fmt.Errorf("a value of the API not understood: %T", v)
}

// jsonOfValue is a Terraform value as the API takes it: numbers whole where they are whole.
func jsonOfValue(v attr.Value) (any, error) {
	if v == nil || v.IsNull() {
		return nil, nil
	}
	if v.IsUnknown() {
		return nil, fmt.Errorf("a value not known yet")
	}
	switch x := v.(type) {
	case basetypes.DynamicValue:
		return jsonOfValue(x.UnderlyingValue())
	case basetypes.StringValue:
		return x.ValueString(), nil
	case basetypes.BoolValue:
		return x.ValueBool(), nil
	case basetypes.NumberValue:
		return numberJSON(x.ValueBigFloat()), nil
	case basetypes.Int64Value:
		return x.ValueInt64(), nil
	case basetypes.Float64Value:
		return x.ValueFloat64(), nil
	case basetypes.ListValue:
		return jsonOfElems(x.Elements())
	case basetypes.TupleValue:
		return jsonOfElems(x.Elements())
	case basetypes.SetValue:
		return jsonOfElems(x.Elements())
	case basetypes.ObjectValue:
		return jsonOfMap(x.Attributes())
	case basetypes.MapValue:
		return jsonOfMap(x.Elements())
	}
	return nil, fmt.Errorf("a value not understood: %T", v)
}

func numberJSON(f *big.Float) any {
	if f == nil {
		return nil
	}
	if f.IsInt() {
		if i, acc := f.Int64(); acc == big.Exact {
			return i
		}
	}
	out, _ := f.Float64()
	return out
}

func jsonOfElems(elems []attr.Value) (any, error) {
	out := make([]any, 0, len(elems))
	for _, e := range elems {
		j, err := jsonOfValue(e)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

func jsonOfMap(m map[string]attr.Value) (any, error) {
	out := make(map[string]any, len(m))
	for k, e := range m {
		j, err := jsonOfValue(e)
		if err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, nil
}

// jsonEqual: two JSON values are one — numbers by their value (85, 85.0 and "85" as a json.Number are one), lists in
// order, objects by their keys.
func jsonEqual(a, b any) bool {
	return reflect.DeepEqual(normal(a), normal(b))
}

func normal(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return x.String()
		}
		return f
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case float32:
		return float64(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normal(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normal(e)
		}
		return out
	}
	return v
}

// objectAttrs: the attributes of a dynamic value that holds an object (or a map), by name.
func objectAttrs(d types.Dynamic) (map[string]attr.Value, error) {
	if d.IsNull() || d.IsUnknown() || d.IsUnderlyingValueNull() {
		return map[string]attr.Value{}, nil
	}
	switch x := d.UnderlyingValue().(type) {
	case basetypes.ObjectValue:
		return x.Attributes(), nil
	case basetypes.MapValue:
		return x.Elements(), nil
	}
	return nil, fmt.Errorf("an object { name = value, … } is expected")
}

// dynamicObject: named values as a dynamic object (the names sorted: one order, one value).
func dynamicObject(vals map[string]attr.Value) (types.Dynamic, error) {
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	typs := make(map[string]attr.Type, len(vals))
	for _, k := range keys {
		typs[k] = vals[k].Type(nil)
	}
	o, diags := types.ObjectValue(typs, vals)
	if diags.HasError() {
		return types.DynamicNull(), fmt.Errorf("%s", diags.Errors()[0].Detail())
	}
	return types.DynamicValue(o), nil
}
