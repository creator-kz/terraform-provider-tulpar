// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var bkDriveRE = regexp.MustCompile(`^(auto|/dev/[A-Za-z0-9_./:-]{1,200})$`)

func init() {
	resources = append(resources, func() resource.Resource {
		return &backupResource{base: needing("backup"), typeName: "_backup_target", kind: "targets",
			title: "the backup target",
			desc: "A target of the own backup — where copies leave the site: S3, a set of removable USB disks or a " +
				"tape library (its tapes are kept in media pools). Everything on a target is encrypted with the " +
				"site's backup key. It is not deleted while a copy policy, a media pool or a restore test names it. " +
				"Needs the licence's function «backup».",
			fields: []bkField{
				{name: "type", kind: "string", required: true, replace: true, enum: []string{"s3", "usb", "tape"},
					desc: "`s3`, `usb` (a set of removable disks) or `tape` (a tape library)."},
				{name: "node", kind: "string", re: bkNodeRE, reSays: "must be a node's name",
					desc: "The node it is reached from (a USB disk or a library is plugged in there)."},
				{name: "endpoint", kind: "string",
					re:     regexp.MustCompile(`^https?://[A-Za-z0-9_.:\[\]-]{1,253}(/[A-Za-z0-9_./-]*)?$`),
					reSays: "must be an http(s) address", desc: "S3: the endpoint, `https://s3.example.kz`."},
				{name: "region", kind: "string", re: regexp.MustCompile(`^[a-z0-9-]{1,64}$`),
					reSays: "must be a region: us-east-1", desc: "S3: the region."},
				{name: "bucket", kind: "string", re: regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`),
					reSays: "must be a bucket's name", desc: "S3: the bucket."},
				{name: "prefix", kind: "string",
					re:     regexp.MustCompile(`^[A-Za-z0-9_.-]{0,64}(/[A-Za-z0-9_.-]{1,64}){0,4}$`),
					reSays: "must be a key prefix: site/dc1", desc: "S3: the prefix of the copies' keys."},
				{name: "access_key", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_+/=.-]{3,128}$`),
					reSays: "must be an access key's id", desc: "S3: the access key's id."},
				{name: "path_style", kind: "bool", desc: "S3: path-style addresses (MinIO, Ceph RGW)."},
				{name: "ca_file", kind: "string", re: bkPathRE, reSays: "must be an absolute path",
					desc: "S3: a CA file on the node for a private endpoint."},
				{name: "immutable_days", kind: "int", min: 0, max: 36500,
					desc: "S3: Object Lock days of each copy (0 — none)."},
				{name: "storage_class", kind: "string", re: regexp.MustCompile(`^[A-Z_]{1,32}$`),
					reSays: "must be a storage class: STANDARD_IA", desc: "S3: the storage class."},
				{name: "part_mib", kind: "int", min: 5, max: 5120, desc: "S3: the part of a multipart upload, MiB."},
				{name: "changer", kind: "string", re: bkDriveRE, reSays: "must be auto or a device under /dev",
					desc: "Tape: the library's changer (`auto` — found by itself)."},
				{name: "drives", kind: "list", re: bkDriveRE, reSays: "must be auto or a device under /dev",
					desc: "Tape: the drives (`auto` — found by themselves)."},
				{name: "block_kib", kind: "int", min: 16, max: 1024, desc: "Tape: the block size, KiB."},
				{name: "dvcid", kind: "bool", desc: "Tape: the library reports barcodes of drives (DVCID)."},
			},
			secret: &bkSecret{attr: "secret_key_wo", version: "secret_key_wo_version", onlyType: "s3",
				desc: "S3: the secret access key."},
		}
	})
}
