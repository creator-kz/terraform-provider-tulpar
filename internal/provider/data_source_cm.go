// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "ansible_runs", desc: "The last runs of Ansible — of templates, commands, Puppet " +
			"agents' installations — newest first, with their outcome. A run itself is an action of the API " +
			"(`POST /cm/ansible/templates/{name}/run`). Needs Tulpar 1.35.0+ and the licence's function «cm».",
			path: "/cm/ansible/runs", need: "cm", items: "runs",
			args: []arg{{name: "status", desc: "Only `running`, `succeeded`, `failed` or `cancelled` ones."}},
			fields: []field{
				{name: "id", typ: str, desc: "The run (its task: `/tasks/{id}`)."},
				{name: "kind", typ: str, desc: "`template`, `adhoc` or `puppet-agent`."},
				{name: "name", typ: str, desc: "The template or what ran."},
				{name: "status", typ: str, desc: "`running`, `succeeded`, `failed` or `cancelled`."},
				{name: "user", typ: str, desc: "Who ran it."}, {name: "trigger", typ: str, desc: "How it was run."},
				{name: "inventory", typ: str, desc: "The inventory."}, {name: "project", typ: str, desc: "The project."},
				{name: "playbook", typ: str, desc: "The playbook."},
				{name: "limit", typ: str, desc: "The hosts it was limited to."},
				{name: "module", typ: str, desc: "A command's module."},
				{name: "check", typ: boo, desc: "A dry run."},
				{name: "started", typ: i64, desc: "When it started (Unix time)."},
				{name: "rc", typ: i64, desc: "The exit code of ansible-playbook (none — running)."},
				{name: "runner", typ: str, desc: "The runner that ran it."}}}),
	)
}
