// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestDynamicJSON: a JSON value of the API ↔ a dynamic value of Terraform — numbers, bools, strings, lists and
// objects — and the semantic equality that keeps a value as the configuration wrote it (85 and 85.0 are one number).
func TestDynamicJSON(t *testing.T) {
	var got any
	if err := json.Unmarshal([]byte(`{"n": 85, "f": 2.5, "b": true, "s": "x", "l": ["a", "b"], "o": {"k": 1}, "z": null}`),
		&got); err != nil {
		t.Fatal(err)
	}
	v, err := valueOfJSON(got)
	if err != nil {
		t.Fatal(err)
	}
	obj, ok := v.(types.Object)
	if !ok {
		t.Fatalf("an object becomes an object: %T", v)
	}
	attrs := obj.Attributes()
	if n := attrs["n"].(types.Number).ValueBigFloat(); n.Cmp(big.NewFloat(85)) != 0 {
		t.Fatalf("a number: %v", n)
	}
	if _, ok := attrs["l"].(types.Tuple); !ok {
		t.Fatalf("a list becomes a tuple (as HCL writes one): %T", attrs["l"])
	}
	back, err := jsonOfValue(obj)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(back)
	if string(b) != `{"b":true,"f":2.5,"l":["a","b"],"n":85,"o":{"k":1},"s":"x","z":null}` {
		t.Fatalf("round trip: %s", b)
	}
	// the configuration's 85 and the site's 85.0 are one value; a string "85" is another
	cfg := types.NumberValue(big.NewFloat(85))
	if !jsonEqual(mustJSON(t, cfg), 85.0) || jsonEqual(mustJSON(t, types.StringValue("85")), 85.0) {
		t.Fatal("semantic equality of numbers")
	}
	list := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("a")})
	if !jsonEqual(mustJSON(t, list), []any{"a"}) || jsonEqual(mustJSON(t, list), []any{"a", "b"}) {
		t.Fatal("semantic equality of lists")
	}
	if !jsonEqual(map[string]any{"k": 1.0}, map[string]any{"k": json.Number("1")}) {
		t.Fatal("semantic equality of objects with a json.Number")
	}
	d := types.DynamicValue(obj)
	keys, err := objectAttrs(d)
	if err != nil || len(keys) != 7 {
		t.Fatalf("the attributes of a dynamic object: %v %v", keys, err)
	}
	if _, err := objectAttrs(types.DynamicValue(types.StringValue("x"))); err == nil {
		t.Fatal("a dynamic string is not an object")
	}
}

func mustJSON(t *testing.T, v attr.Value) any {
	t.Helper()
	got, err := jsonOfValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
