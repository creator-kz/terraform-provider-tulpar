// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// 1.2.1: the provider is built with a Go that still gets security fixes and with the modules' fixes of the Go
// vulnerability database. 1.2.0 asked for go 1.25.8 — a line without fixes since Go 1.27 (August 2026) — and its
// golang.org/x/net, golang.org/x/text and google.golang.org/grpc were older than the fixes of GO-2026-5026,
// GO-2026-6610, GO-2026-7051, GO-2026-5970 and GO-2026-6348 among others. The go line is the floor of the build:
// with GOTOOLCHAIN=local an older Go stops there.

// Go 1.27.5 and 1.26.12 (8 December 2026) are the patched releases of the two supported lines; 1.27.5, so that no
// 1.27.x below it passes either.
var goFloor = []int{1, 27, 5}

var moduleFloors = map[string][]int{
	"golang.org/x/net":           {0, 64, 0}, // GO-2026-7051, GO-2026-7052 and the HTTP/2 ones before them
	"golang.org/x/text":          {0, 39, 0}, // GO-2026-5970
	"google.golang.org/grpc":     {1, 86, 0}, // GO-2026-6061, GO-2026-6348, GO-2026-6443
	"golang.org/x/crypto":        {0, 50, 0},
	"google.golang.org/protobuf": {1, 36, 11},
}

func parseVersion(t *testing.T, s string) []int {
	t.Helper()
	var out []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			t.Fatalf("version %q: %v", s, err)
		}
		out = append(out, n)
	}
	return out
}

func atLeast(got, floor []int) bool {
	for i := range floor {
		g := 0
		if i < len(got) {
			g = got[i]
		}
		if g != floor[i] {
			return g > floor[i]
		}
	}
	return true
}

func goMod(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheGoLineIsAPatchedRelease(t *testing.T) {
	m := regexp.MustCompile(`(?m)^go (\d+\.\d+(?:\.\d+)?)$`).FindStringSubmatch(goMod(t))
	if m == nil {
		t.Fatal("no go line in go.mod")
	}
	if !atLeast(parseVersion(t, m[1]), goFloor) {
		t.Fatalf("go %s: below go1.27.5, a Go without the latest security fixes", m[1])
	}
}

func TestTheModulesHaveTheirSecurityFixes(t *testing.T) {
	mod := goMod(t)
	for path, floor := range moduleFloors {
		m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(path) + ` v(\d+\.\d+\.\d+)\b`).FindStringSubmatch(mod)
		if m == nil {
			t.Errorf("%s: not in go.mod", path)
			continue
		}
		if !atLeast(parseVersion(t, m[1]), floor) {
			t.Errorf("%s v%s: below %v", path, m[1], floor)
		}
	}
}
