// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// shrinks are the disks a plan would make smaller (a disk only grows): «scsi0: 32 GiB → 20 GiB».
func shrinks(was, want []diskModel) []string {
	size := map[string]int64{}
	for _, d := range was {
		if !d.SizeGiB.IsNull() && !d.SizeGiB.IsUnknown() {
			size[d.Interface.ValueString()] = d.SizeGiB.ValueInt64()
		}
	}
	var out []string
	for _, d := range want {
		k := d.Interface.ValueString()
		if old, ok := size[k]; ok && !d.SizeGiB.IsUnknown() && d.SizeGiB.ValueInt64() < old {
			out = append(out, fmt.Sprintf("%s: %d GiB → %d GiB", k, old, d.SizeGiB.ValueInt64()))
		}
	}
	return out
}

// vmCalls makes a VM's changes one after another: the first change of its configuration carries the ETag read (a
// configuration changed since is refused with 412 and nothing is changed), the next ones none — each moves the ETag.
type vmCalls struct {
	c    *client.Client
	base string // /vms/{cluster}/{vmid}
	etag string
}

func (v *vmCalls) config(ctx context.Context, method, path string, body any) (*client.Response, error) {
	resp, _, err := v.c.Change(ctx, client.Request{Method: method, Path: v.base + path, Body: body, IfMatch: v.etag})
	v.etag = ""
	return resp, err
}

func (v *vmCalls) other(ctx context.Context, method, path string, body any) error {
	_, _, err := v.c.Change(ctx, client.Request{Method: method, Path: path, Body: body})
	return err
}

// disks makes the VM's disks the wanted ones: a disk grown, moved to another storage, added (on the bus's first
// free slot — so a bus's disks are numbered in a row), or — not wanted — detached and destroyed.
func (v *vmCalls) disks(ctx context.Context, have, want []diskModel, storage string, read func() (map[string]any, error)) error {
	cur := map[string]diskModel{}
	for _, d := range have {
		cur[d.Interface.ValueString()] = d
	}
	wanted := map[string]bool{}
	for _, d := range want {
		k := d.Interface.ValueString()
		wanted[k] = true
		h, ok := cur[k]
		if !ok {
			store := storage
			if !d.Storage.IsNull() && !d.Storage.IsUnknown() && d.Storage.ValueString() != "" {
				store = d.Storage.ValueString()
			}
			bus, _ := splitKey(k)
			resp, err := v.config(ctx, "POST", "/disks", map[string]any{"storage": store,
				"size_gib": d.SizeGiB.ValueInt64(), "bus": bus})
			if err != nil {
				return fmt.Errorf("disk %s: %w", k, err)
			}
			var got struct {
				Disk string `json:"disk"`
			}
			if resp != nil && resp.JSON(&got) == nil && got.Disk != "" && got.Disk != k {
				return fmt.Errorf("the platform put the new disk on %s, not %s: number a bus's disks in a row "+
					"(scsi0, scsi1, …)", got.Disk, k)
			}
			continue
		}
		if s := d.Storage.ValueString(); !d.Storage.IsNull() && !d.Storage.IsUnknown() && s != "" &&
			s != h.Storage.ValueString() {
			if _, err := v.config(ctx, "POST", "/disks/"+k+"/move", map[string]any{"storage": s}); err != nil {
				return fmt.Errorf("disk %s: %w", k, err)
			}
		}
		if grow := d.SizeGiB.ValueInt64() - h.SizeGiB.ValueInt64(); grow < 0 {
			return fmt.Errorf("disk %s is %d GiB: a disk does not shrink to %d GiB — give its size or more", k,
				h.SizeGiB.ValueInt64(), d.SizeGiB.ValueInt64())
		} else if grow > 0 {
			if _, err := v.config(ctx, "POST", "/disks/"+k+"/resize", map[string]any{"grow_gib": grow}); err != nil {
				return fmt.Errorf("disk %s: %w", k, err)
			}
		}
	}
	for _, d := range have {
		k := d.Interface.ValueString()
		if wanted[k] {
			continue
		}
		conf, err := read()
		if err != nil {
			return err
		}
		vol, _, _ := strings.Cut(asString(conf[k]), ",")
		if _, err := v.config(ctx, "POST", "/disks/"+k+"/detach", map[string]any{}); err != nil {
			return fmt.Errorf("disk %s: %w", k, err)
		}
		if conf, err = read(); err != nil {
			return err
		}
		unused := ""
		for key, val := range conf {
			if strings.HasPrefix(key, "unused") && asString(val) == vol {
				unused = key
			}
		}
		if unused == "" {
			return fmt.Errorf("disk %s: detached, but not found among the unused disks to destroy", k)
		}
		if _, err := v.config(ctx, "POST", "/disks/"+unused+"/destroy", map[string]any{"confirm": unused}); err != nil {
			return fmt.Errorf("disk %s (%s): %w", k, unused, err)
		}
	}
	return nil
}
