// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Index is the API's root (GET /api/v1/): its version and what it can do beyond 1.30.
type Index struct {
	API          string   `json:"api"`
	Version      string   `json:"version"`
	OpenAPI      string   `json:"openapi"`
	Capabilities []string `json:"capabilities"`
}

// Index reads the root once (a site's capabilities do not change while the provider runs).
func (c *Client) Index(ctx context.Context) (*Index, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.index != nil {
		return c.index, nil
	}
	resp, err := c.Do(ctx, Request{Path: "/"})
	if err != nil {
		return nil, err
	}
	var idx Index
	if err := resp.JSON(&idx); err != nil {
		return nil, fmt.Errorf("tulpar API GET /: %w", err)
	}
	c.index = &idx
	return c.index, nil
}

// closedBy names the function of the site's licence a capability needs.
var closedBy = map[string]string{"ipam": "ipam", "backup": "backup", "vdi": "vdi", "k8s": "k8s",
	"services": "services", "san": "san", "tuning": "tuning", "cm": "cm", "provision": "provision", "fabric": "fabric",
	"oncall": "oncall", "gsm": "gsm", "updates": "updates", "ai": "ai", "evi.backup": "backup", "web-apps": "apps",
	"acceptance": "acceptance", "k8s.ci": "k8s", "k8s.delivery": "k8s"}

// since is the Tulpar that brought a capability (the rest came with 1.31.0).
var since = map[string]string{"backup": "1.32.0", "vdi": "1.33.0", "k8s": "1.34.0", "services": "1.34.0",
	"san": "1.34.0", "tuning": "1.34.0", "cm": "1.35.0", "provision": "1.36.0", "fabric": "1.36.0",
	"controllers": "1.36.0", "settings": "1.37.0", "notify": "1.37.0", "oncall": "1.37.0", "gsm": "1.37.0",
	"licence.keys": "1.37.0", "updates": "1.37.0", "ai": "1.37.0", "guests.reads": "1.38.0", "evi.tasks": "1.38.0",
	"evi.backup": "1.38.0", "web-apps": "1.38.0", "acceptance": "1.38.0", "k8s.ci": "1.58.0",
	"k8s.delivery": "1.59.0"}

// Need is nil when the API has every capability named, else an error naming the missing ones, the site's version
// and what brings them.
func (c *Client) Need(ctx context.Context, capabilities ...string) error {
	idx, err := c.Index(ctx)
	if err != nil {
		return err
	}
	var missing, licence []string
	for _, want := range capabilities {
		if !slices.Contains(idx.Capabilities, want) {
			missing = append(missing, want)
			if fn, ok := closedBy[want]; ok && !slices.Contains(licence, fn) {
				licence = append(licence, fn)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	needs := "1.31.0"
	for _, m := range missing {
		if v, ok := since[m]; ok && v > needs { // the versions compared are all 1.xx.0
			needs = v
		}
	}
	text := fmt.Sprintf("the Tulpar API at %s (version %s) lacks %s: it needs Tulpar %s or later",
		c.Endpoint(), orUnknown(idx.Version), strings.Join(missing, ", "), needs)
	if len(licence) > 0 {
		text += fmt.Sprintf(" and the site licence's function %s", strings.Join(licence, ", "))
	}
	return fmt.Errorf("%s", text)
}

func orUnknown(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

// List reads every page of a list (its «next» cursor followed) → its items and the warnings it gave.
func (c *Client) List(ctx context.Context, path string, query url.Values) ([]json.RawMessage, []string, error) {
	var items []json.RawMessage
	var warnings []string
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", "500")
	for {
		resp, err := c.Do(ctx, Request{Path: path, Query: q})
		if err != nil {
			return nil, nil, err
		}
		var page struct {
			Items    []json.RawMessage `json:"items"`
			Next     *string           `json:"next"`
			Warnings []any             `json:"warnings"`
		}
		if err := resp.JSON(&page); err != nil {
			return nil, nil, fmt.Errorf("tulpar API GET %s: %w", path, err)
		}
		items = append(items, page.Items...)
		for _, w := range page.Warnings {
			warnings = append(warnings, fmt.Sprint(w))
		}
		if page.Next == nil || *page.Next == "" {
			return items, warnings, nil
		}
		q.Set("cursor", *page.Next)
	}
}
