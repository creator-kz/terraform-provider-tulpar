// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// ipamView is the IPAM as GET /ipam shows it: its pools, tenants and segments, and its digest — the ETag of the whole
// IPAM, which every change of it moves.
type ipamView struct {
	IPAM struct {
		Pools    []map[string]any `json:"pools"`
		Segments []map[string]any `json:"segments"`
	} `json:"ipam"`
	Digest string `json:"digest"`
}

func readIPAM(ctx context.Context, c *client.Client) (*ipamView, error) {
	resp, err := c.Do(ctx, client.Request{Path: "/ipam"})
	if err != nil {
		return nil, err
	}
	var v ipamView
	if err := resp.JSON(&v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (v *ipamView) pool(name string) map[string]any {
	for _, p := range v.IPAM.Pools {
		if asString(p["name"]) == name {
			return p
		}
	}
	return nil
}

func (v *ipamView) segment(id string) map[string]any {
	for _, s := range v.IPAM.Segments {
		if asString(s["id"]) == id {
			return s
		}
	}
	return nil
}

// settingsTag is an IPAM object's own ETag, the provider's: the API's ETag is the whole IPAM's digest, which a change
// of another pool or segment moves too — so the provider compares the object's settings read at plan with those read
// again just before its change (and passes the digest read then).
func settingsTag(obj map[string]any, keys ...string) string {
	if obj == nil {
		return ""
	}
	pick := map[string]any{}
	for _, k := range keys {
		pick[k] = obj[k]
	}
	raw, _ := json.Marshal(pick) // keys sorted
	sum := sha1.Sum(raw)         // a fingerprint, as the API's ETags are
	return hex.EncodeToString(sum[:])
}

// ipamChange makes a change of the IPAM, one at a time in the provider (with every cluster's apply when clusters):
// the object read again must still be the one read at plan (was — its settingsTag; "" — a new one; now gives ""
// for an object gone since), then do runs with the IPAM read then (its digest goes as If-Match).
func (b *base) ipamChange(ctx context.Context, diags *diag.Diagnostics, what, was string, clusters bool,
	now func(*ipamView) string, do func(*ipamView) error) {
	targets := []string{"ipam"}
	if clusters {
		cs, err := clusterNames(ctx, b.c)
		if err != nil {
			fail(diags, what, err)
			return
		}
		targets = append(targets, cs...)
	}
	release, err := hold(ctx, targets...)
	if err != nil {
		diags.AddError(what, err.Error())
		return
	}
	defer release()
	v, err := readIPAM(ctx, b.c)
	if err != nil {
		fail(diags, what, err)
		return
	}
	if cur := now(v); was != "" && cur != "" && cur != was { // gone since: deleted already, or made again
		diags.AddError(what+": changed since it was read", "The object was changed (in the console or by another "+
			"client) after Terraform read it. Run plan again to see the change, then apply.")
		return
	}
	if err := do(v); err != nil {
		fail(diags, what, err)
	}
}

// ipamApply applies the SDN the IPAM's change left waiting, in every cluster.
func ipamApply(ctx context.Context, c *client.Client) error {
	_, _, err := c.Change(ctx, client.Request{Method: "POST", Path: "/ipam/apply", Body: map[string]any{}})
	return err
}

func ipamSegmentPath(id string, more ...string) string {
	p := "/ipam/segments/" + url.PathEscape(id)
	for _, s := range more {
		p += "/" + url.PathEscape(s)
	}
	return p
}
