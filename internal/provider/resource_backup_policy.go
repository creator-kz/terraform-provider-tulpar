// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	bkStorageRE  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
	bkScheduleRE = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,200}$`)
	bkGuestRE    = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,128}$`)
)

// bkGuests: which guests a copy policy or a restore test takes.
var bkGuests = bkField{name: "guests", kind: "object",
	desc: "Which guests: `all`, or by `names`, `tags` or `pools` (`random` — that many at random, for a restore " +
		"test); `exclude` — names left out. None given — every guest.",
	sub: []bkField{
		{name: "all", kind: "bool", desc: "Every guest."},
		{name: "names", kind: "list", re: bkGuestRE, reSays: "must be a guest's name", desc: "Guests by name."},
		{name: "tags", kind: "list", re: regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,64}$`), reSays: "must be a tag",
			desc: "Guests with these tags."},
		{name: "pools", kind: "list", re: regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`), reSays: "must be a pool's name",
			desc: "Guests of these resource pools."},
		{name: "exclude", kind: "list", re: bkGuestRE, reSays: "must be a guest's name", desc: "Guests left out."},
		{name: "random", kind: "int", min: 1, max: 50, desc: "That many guests at random."},
	}}

func init() {
	keep := func(name, desc string) bkField {
		return bkField{name: name, kind: "int", min: 0, max: 10000, desc: desc}
	}
	resources = append(resources, func() resource.Resource {
		return &backupResource{base: needing("backup"), typeName: "_backup_policy", kind: "policies",
			title: "the copy policy",
			desc: "A copy policy of the own backup: which backups of EVI's backup repositories go to a target (or a " +
				"tape media pool), when, and how many are kept there (generations: last, hourly, daily, weekly, " +
				"monthly, yearly). The console's backup service runs it on its schedule. Deleting it keeps the " +
				"copies made in the catalog and on the target. Needs the licence's function «backup».",
			fields: []bkField{
				{name: "from", kind: "list", required: true, re: bkStorageRE, reSays: "must be a storage's name",
					desc: "The backup repositories (EVI's storages) whose backups it copies."},
				{name: "to", kind: "string", required: true, re: backupNameRE,
					reSays: "must be the name of a target or a media pool",
					desc:   "A target (`tulpar_backup_target`, not a tape library) or a media pool of a library."},
				bkGuests,
				{name: "select", kind: "string", enum: []string{"latest", "new"},
					desc: "`latest` — the newest backup of each guest, `new` — every backup not copied yet."},
				{name: "schedule", kind: "string", required: true, re: bkScheduleRE, reSays: "must be one line",
					desc: "When it runs: `daily`, `sun 03:00`, `*-*-01 05:00` (the calendar of the console)."},
				{name: "keep", kind: "object", desc: "How many copies the target keeps (generations); none — all.",
					sub: []bkField{keep("last", "The last copies."), keep("hourly", "One an hour."),
						keep("daily", "One a day."), keep("weekly", "One a week."), keep("monthly", "One a month."),
						keep("yearly", "One a year.")}},
				{name: "enabled", kind: "bool", desc: "false — it does not run on its schedule."},
			},
		}
	})
}
