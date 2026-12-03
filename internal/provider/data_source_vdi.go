// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "vdi_desktops", desc: "The desktops of a VDI pool as the console's VDI service " +
			"keeps them: their state, node, user and owner." + vdiNeeds,
			path: "/vdi/pools/{pool}/desktops", need: "vdi", items: "desktops",
			args: []arg{{name: "pool", inPath: true, desc: "The pool (`tulpar_vdi_pool`'s `name`)."}},
			fields: []field{
				{name: "vmid", typ: i64, desc: "Its VM."}, {name: "name", typ: str, desc: "The VM's name."},
				{name: "pool", typ: str, desc: "Its pool."}, {name: "cluster", typ: str, desc: "Its cluster."},
				{name: "node", typ: str, desc: "The node it runs on."},
				{name: "state", typ: str, desc: "`provisioning`, `available`, `reserved`, `in_use`, `assigned`, " +
					"`refreshing`, `deleting`, `maintenance`, `error`."},
				{name: "user", typ: str, desc: "Who uses it now."},
				{name: "owner", typ: str, desc: "Whose it is (a dedicated pool's)."},
				{name: "since", typ: i64, desc: "Since when it is in its state (Unix time)."},
				{name: "error", typ: str, desc: "What went wrong with it."},
				{name: "protocol", typ: str, desc: "The protocol of its session."}}}),
		newList(listSpec{typeName: "vdi_sessions", desc: "The sessions of the VDI desktops and RDS farms of the " +
			"clusters the application sees." + vdiNeeds,
			path: "/vdi/sessions", need: "vdi", items: "sessions",
			args: []arg{{name: "user", desc: "Only this user's."}, {name: "pool", desc: "Only this pool's."},
				{name: "farm", desc: "Only this farm's."}},
			fields: []field{
				{name: "id", typ: str, desc: "The session."}, {name: "user", typ: str, desc: "Its user."},
				{name: "pool", typ: str, desc: "Its pool (a desktop's)."},
				{name: "farm", typ: str, desc: "Its farm (an RDS session's)."},
				{name: "vmid", typ: i64, desc: "The VM it runs on."},
				{name: "desktop", typ: str, desc: "The VM's name."},
				{name: "protocol", typ: str, desc: "`spice`, `html5` or `rdp`."},
				{name: "started", typ: i64, desc: "When it began (Unix time)."}}}),
		newList(listSpec{typeName: "vdi_devices", desc: "The thin clients enrolled at the site, with their " +
			"policies; reading them takes «vdi.devices» or «vdi.sessions» at «/»." + vdiNeeds,
			path: "/vdi/devices", need: "vdi", items: "devices",
			args: []arg{{name: "policy", desc: "Only of this client policy."}, {name: "state", desc: "Only in this state."}},
			fields: []field{
				{name: "id", typ: str, desc: "The device: `d-…`."}, {name: "name", typ: str, desc: "Its name."},
				{name: "note", typ: str, desc: "A note on it."},
				{name: "policy", typ: str, desc: "Its client policy (none — the default)."},
				{name: "disabled", typ: boo, desc: "It is blocked."},
				{name: "state", typ: str, desc: "What it shows now: `setup`, `login`, `menu`, `connecting`, " +
					"`desktop`, `locked`."},
				{name: "user", typ: str, desc: "Who is signed in on it."},
				{name: "ip", typ: str, desc: "The address it calls from."},
				{name: "hostname", typ: str, desc: "Its host name."}, {name: "os", typ: str, desc: "Its system."},
				{name: "version", typ: str, desc: "Its client's version."},
				{name: "last_seen", typ: i64, desc: "Its last call (Unix time)."},
				{name: "enrolled", typ: i64, desc: "When it was enrolled (Unix time)."}}}),
	)
}
