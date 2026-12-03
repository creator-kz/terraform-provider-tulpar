// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func init() {
	resources = append(resources, func() resource.Resource {
		return &backupResource{base: needing("backup"), typeName: "_backup_restore_test", kind: "restore-tests",
			title: "the restore test",
			desc: "A restore test of the own backup: on its schedule it restores guests from a repository, a target or " +
				"a media pool into new VMs with their network down, starts them, waits for the guest agent and " +
				"deletes them; a failure raises a critical alert. From a disk or a tape only guests of the target " +
				"node's cluster are restored. Needs the licence's function «backup».",
			fields: []bkField{
				{name: "from", kind: "string", required: true, re: bkStorageRE,
					reSays: "must be a repository, a target or a media pool",
					desc:   "A repository, a target or a media pool whose copies it restores."},
				bkGuests,
				{name: "schedule", kind: "string", required: true, re: bkScheduleRE, reSays: "must be one line",
					desc: "When it runs: `*-*-01 05:00` (the calendar of the console)."},
				{name: "storage", kind: "string", re: bkStorageRE, reSays: "must be a storage's name",
					desc: "Where the guests are restored (`local-lvm` unless given)."},
				{name: "node", kind: "string", re: bkNodeRE, reSays: "must be a node's name",
					desc: "The node they are restored on (its cluster's copies only)."},
				{name: "boot", kind: "bool", desc: "Start each restored guest and wait for its agent."},
				{name: "enabled", kind: "bool", desc: "false — it does not run on its schedule."},
			},
		}
	})
}
