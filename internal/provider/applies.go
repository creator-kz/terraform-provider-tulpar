// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// Applies that change networking (SDN, IPAM, a node's interfaces) run one at a time per target inside the provider:
// several such resources in one apply wait for each other instead of starting EVI's applies at once. A target is
// "cluster:<name>" or "node:<name>"; the IPAM's changes hold "ipam" and every cluster (its apply is every cluster's).
var gates sync.Map // target → a semaphore of one

func gateOf(target string) chan struct{} {
	g, _ := gates.LoadOrStore(target, make(chan struct{}, 1))
	return g.(chan struct{})
}

// hold takes the gates of the targets — in one order, so two holders of overlapping sets never wait for each other in
// a circle — and gives their release; the context's end stops the wait.
func hold(ctx context.Context, targets ...string) (release func(), err error) {
	ts := slices.Clone(targets)
	slices.Sort(ts)
	ts = slices.Compact(ts)
	var taken []chan struct{}
	release = func() {
		for i := len(taken) - 1; i >= 0; i-- {
			<-taken[i]
		}
	}
	for _, t := range ts {
		g := gateOf(t)
		select {
		case g <- struct{}{}:
			taken = append(taken, g)
		case <-ctx.Done():
			release()
			return nil, fmt.Errorf("waiting for the other applies of %s: %w", t, ctx.Err())
		}
	}
	return release, nil
}

// clusterNames are the platform's clusters (the gates an apply of every cluster holds).
func clusterNames(ctx context.Context, c *client.Client) ([]string, error) {
	items, _, err := c.List(ctx, "/clusters", nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, raw := range items {
		var it struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &it); err == nil && it.ID != "" {
			out = append(out, "cluster:"+it.ID)
		}
	}
	return out, nil
}

// sdnApply applies a cluster's pending SDN (EVI's task, waited for). Every change waiting in the cluster is applied,
// the console's too: that is what an apply of SDN does.
func sdnApply(ctx context.Context, c *client.Client, cluster string, diags *diag.Diagnostics) {
	if _, _, err := c.Change(ctx, client.Request{Method: "POST", Path: "/sdn/" + url.PathEscape(cluster) + "/apply",
		Body: map[string]any{}}); err != nil {
		fail(diags, "The change is saved, its apply failed (it waits in the cluster; the next apply applies it)", err)
	}
}
