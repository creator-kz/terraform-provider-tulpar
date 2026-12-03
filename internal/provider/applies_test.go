// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestHoldOneAtATime: the applies of one target follow one another.
func TestHoldOneAtATime(t *testing.T) {
	var now, most atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := hold(context.Background(), "cluster:t-one")
			if err != nil {
				t.Error(err)
				return
			}
			n := now.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(2 * time.Millisecond)
			now.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Fatalf("%d applies of one target at once", most.Load())
	}
}

// TestHoldOtherTargetsAtOnce: other targets do not wait; overlapping sets taken in either order do not deadlock.
func TestHoldOtherTargetsAtOnce(t *testing.T) {
	a, err := hold(context.Background(), "cluster:t-a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, err := hold(ctx, "cluster:t-b")
	if err != nil {
		t.Fatalf("another target waited: %v", err)
	}
	a()
	b()
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sets := [][]string{{"cluster:t-x", "cluster:t-y", "ipam"}, {"ipam", "cluster:t-y", "cluster:t-x"}}
			release, err := hold(ctx, sets[i%2]...)
			if err != nil {
				t.Error(err)
				return
			}
			release()
		}()
	}
	wg.Wait()
}

// TestHoldStopsWithTheContext: a wait ends with its context, and gives back what it had taken.
func TestHoldStopsWithTheContext(t *testing.T) {
	release, err := hold(context.Background(), "cluster:t-z")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := hold(ctx, "cluster:t-w", "cluster:t-z"); err == nil {
		t.Fatal("took a gate held by another")
	}
	release()
	got, err := hold(context.Background(), "cluster:t-w", "cluster:t-z") // t-w was given back
	if err != nil {
		t.Fatal(err)
	}
	got()
}
