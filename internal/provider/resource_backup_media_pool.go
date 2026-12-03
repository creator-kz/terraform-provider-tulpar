// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func init() {
	resources = append(resources, func() resource.Resource {
		return &backupResource{base: needing("backup"), typeName: "_backup_media_pool", kind: "media-pools",
			title: "the media pool",
			desc: "A media pool of a tape library: its tapes, how long a media set is kept and when a new set " +
				"begins. Copy policies write to tapes through a pool. It is not deleted while a copy policy or a " +
				"restore test names it. Needs the licence's function «backup».",
			fields: []bkField{
				{name: "target", kind: "string", required: true, re: backupNameRE,
					reSays: "must be the name of a tape target", desc: "The tape library (a `tulpar_backup_target` of " +
						"the type `tape`)."},
				{name: "media_set", kind: "string", enum: []string{"never", "day", "week", "month"},
					desc: "When a new media set begins: `never`, `day`, `week` or `month`."},
				{name: "retention_days", kind: "int", min: 1, max: 36500,
					desc: "How long a media set is kept before its tapes are written again."},
				{name: "offsite", kind: "bool", desc: "Its tapes leave the site (the console asks to take them out)."},
				{name: "barcodes", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9*?\[\]-]{1,32}$`),
					reSays: "must be a barcode pattern: W*L8", desc: "The barcodes of its tapes (a pattern)."},
			},
		}
	})
}
