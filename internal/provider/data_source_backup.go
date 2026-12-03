// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "backup_copies", desc: "The catalog of the own backup: the copies on the " +
			"targets of the clusters the application sees. Needs the licence's function «backup».",
			path: "/backup/copies", need: "backup", items: "copies",
			args: []arg{{name: "cluster", desc: "Only this cluster's guests."}, {name: "vmid", desc: "Only this guest's."},
				{name: "policy", desc: "Only this copy policy's."}, {name: "target", desc: "Only on this target."}},
			fields: []field{
				{name: "id", typ: i64, desc: "Its number in the catalog (a restore takes it)."},
				{name: "policy", typ: str, desc: "The copy policy that made it."},
				{name: "target", typ: str, desc: "The target it is on."},
				{name: "cluster", typ: str, desc: "The guest's cluster."}, {name: "vmid", typ: i64, desc: "The guest."},
				{name: "type", typ: str, desc: "`qemu` or `lxc`."}, {name: "guest", typ: str, desc: "The guest's name."},
				{name: "name", typ: str, desc: "The backup's archive."},
				{name: "location", typ: str, desc: "Where it is on the target."},
				{name: "ctime", typ: i64, desc: "When the backup was made (Unix time)."},
				{name: "created", typ: i64, desc: "When the copy was made (Unix time)."},
				{name: "plain", typ: i64, desc: "Bytes of the backup."},
				{name: "written", typ: i64, desc: "Bytes written to the target (encrypted)."},
				{name: "verified", typ: i64, desc: "When it was last verified (Unix time; none — never)."},
				{name: "restored", typ: i64, desc: "When a restore test restored it (Unix time; none — never)."}}}),
		newList(listSpec{typeName: "backup_runs", desc: "The latest runs of the own backup: copies, verifications, " +
			"restores, restore tests and work on the nodes. Needs the licence's function «backup».",
			path: "/backup/runs", need: "backup", items: "runs",
			args: []arg{{name: "policy", desc: "Only this copy policy's (a restore test's — `test:<name>`)."},
				{name: "kind", desc: "Only this kind: `copy`, `verify`, `restore`, `test`, `scan`, `delete`…"},
				{name: "state", desc: "Only in this state: `running`, `done`, `failed`, `partial`, `lost`."}},
			fields: []field{
				{name: "id", typ: str, desc: "The run's id."}, {name: "kind", typ: str, desc: "Its kind."},
				{name: "policy", typ: str, desc: "Its copy policy or restore test."},
				{name: "target", typ: str, desc: "Its target."}, {name: "node", typ: str, desc: "The node it ran on."},
				{name: "state", typ: str, desc: "`running`, `done`, `failed`, `partial`, `lost`."},
				{name: "started", typ: i64, desc: "Unix time."}, {name: "finished", typ: i64, desc: "Unix time."},
				{name: "ok", typ: i64, desc: "1 — it succeeded, 0 — it did not; none — still running."},
				{name: "archives", typ: i64, desc: "Archives it handled."}, {name: "bytes", typ: i64, desc: "Bytes."},
				{name: "error", typ: str, desc: "Why it failed."}, {name: "user", typ: str, desc: "Who started it."}}}),
	)
}
