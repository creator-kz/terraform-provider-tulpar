// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "sites", desc: "The sites of the platform.", path: "/sites", paged: true,
			items: "sites", fields: []field{
				{name: "id", typ: str, desc: "The site's name."}, {name: "title", typ: str, desc: "What people read."},
				{name: "clusters", typ: slist, desc: "Its clusters."}, {name: "nodes", typ: i64, desc: "Its nodes."}}}),
		newList(listSpec{typeName: "clusters", desc: "The clusters of the platform.", path: "/clusters", paged: true,
			items: "clusters", fields: []field{
				{name: "id", typ: str, desc: "The cluster's name."},
				{name: "sites", typ: slist, desc: "The sites its nodes are at."},
				{name: "nodes", typ: i64, desc: "Its nodes."}, {name: "nodes_online", typ: i64, desc: "Its nodes online."},
				{name: "quorate", typ: boo, desc: "Its nodes have quorum."}}}),
		newList(listSpec{typeName: "nodes", desc: "The nodes, all or of one cluster.", path: "/nodes", paged: true,
			args:  []arg{{name: "cluster", desc: "Only this cluster's nodes."}},
			items: "nodes", fields: []field{
				{name: "name", from: "id", typ: str, desc: "The node's name."}, {name: "cluster", typ: str, desc: "Its cluster."},
				{name: "site", typ: str, desc: "Its site."}, {name: "ip", typ: str, desc: "Its management address."},
				{name: "status", typ: str, desc: "`online` or `offline`."}, {name: "cpus", typ: i64, desc: "Its processor threads."},
				{name: "mem_total", typ: i64, desc: "Bytes."}, {name: "maintenance", typ: boo, desc: "In maintenance."},
				{name: "controller", typ: boo, desc: "A controller of the platform."}}}),
		newList(listSpec{typeName: "storages", desc: "The storages of the nodes.", path: "/storages", paged: true,
			args:  []arg{{name: "cluster", desc: "Only this cluster's."}, {name: "node", desc: "Only this node's."}},
			items: "storages", fields: []field{
				{name: "id", typ: str, desc: "Its id in the API."}, {name: "cluster", typ: str, desc: "Its cluster."},
				{name: "node", typ: str, desc: "Its node."}, {name: "site", typ: str, desc: "Its node's site."},
				{name: "storage", typ: str, desc: "The storage's name, as disks and files name it."},
				{name: "type", typ: str, desc: "EVI's type: `rbd`, `lvmthin`, `dir`, `zfspool`, `nfs`…"},
				{name: "shared", typ: boo, desc: "The nodes of the cluster share it."},
				{name: "status", typ: str, desc: "`available` or why not."}, {name: "used", typ: i64, desc: "Bytes."},
				{name: "total", typ: i64, desc: "Bytes."},
				{name: "content", typ: slist, desc: "What it keeps: images, rootdir, iso, vztmpl, import…"}}}),
		newList(listSpec{typeName: "storage_content", desc: "What a storage of a node keeps: images, ISO images, " +
			"cloud images (import), container templates.", path: "/storages/{cluster}/{node}/{storage}/content",
			args: []arg{{name: "cluster", inPath: true, desc: "The cluster."}, {name: "node", inPath: true, desc: "The node."},
				{name: "storage", inPath: true, desc: "The node's storage: `local`."},
				{name: "content", desc: "Only this kind: iso, import, vztmpl, images, rootdir, backup."}},
			items: "files", fields: []field{
				{name: "volid", typ: str, desc: "The volume's id, as a VM's source takes it."},
				{name: "content", typ: str, desc: "Its kind: iso, import, vztmpl, images, rootdir, backup."},
				{name: "size", typ: i64, desc: "Bytes."}, {name: "format", typ: str, desc: "`iso`, `qcow2`, `raw`, `tzst`…"},
				{name: "vmid", typ: str, desc: "The guest a disk or a backup belongs to."},
				{name: "notes", typ: str, desc: "Its notes (a backup's)."}}}),
		newList(listSpec{typeName: "vms", desc: "The VMs and templates the application sees.", path: "/vms",
			paged: true, args: []arg{{name: "cluster", desc: "Only this cluster's."}, {name: "name", desc: "Only this name."},
				{name: "pool", desc: "Only this resource pool's."},
				{name: "template", isBool: true, desc: "true — only templates, false — only VMs."}},
			items: "vms", fields: guestFields}),
		newList(listSpec{typeName: "containers", desc: "The containers the application sees.", path: "/containers",
			paged: true, args: []arg{{name: "cluster", desc: "Only this cluster's."}, {name: "name", desc: "Only this name."},
				{name: "pool", desc: "Only this resource pool's."},
				{name: "template", isBool: true, desc: "true — only templates, false — only containers."}},
			items: "containers", fields: guestFields}),
		newList(listSpec{typeName: "networks", desc: "The VNets of SDN in the clusters.", path: "/networks",
			paged: true, args: []arg{{name: "cluster", desc: "Only this cluster's."}},
			items: "networks", fields: []field{
				{name: "id", typ: str, desc: "«cluster/vnet»."}, {name: "cluster", typ: str, desc: "Its cluster."},
				{name: "zone", typ: str, desc: "Its SDN zone."}, {name: "vnet", typ: str, desc: "The VNet, as a VM's adapter names its bridge."},
				{name: "tag", typ: i64, desc: "Its VLAN or VXLAN tag."}, {name: "subnets", typ: slist, desc: "Its subnets."}}}),
		newList(listSpec{typeName: "roles", desc: "The roles of the platform.", path: "/roles",
			items: "roles", fields: []field{
				{name: "name", typ: str, desc: "The role's name, as a binding names it."}, {name: "title", typ: str, desc: "What people read."},
				{name: "privileges", typ: slist, desc: "Its privileges."},
				{name: "builtin", typ: boo, desc: "A built-in role: not changed."}}}),
		newList(listSpec{typeName: "privileges", desc: "The privileges of the API's operations a role may hold.",
			path: "/privileges", from: "operations",
			items: "privileges", fields: []field{
				{name: "id", typ: str, desc: "The privilege, as a role holds it: `vm.power.start`."},
				{name: "title", typ: str, desc: "What people read."}, {name: "description", typ: str, desc: "What it allows."},
				{name: "global", typ: boo, desc: "Only a binding at «/» grants it."}}}),
	)
}

var guestFields = []field{
	{name: "id", typ: str, desc: "«cluster/vmid»."}, {name: "cluster", typ: str, desc: "Its cluster."},
	{name: "vmid", typ: i64, desc: "Its number."}, {name: "name", typ: str, desc: "Its name."},
	{name: "node", typ: str, desc: "The node it is on now."}, {name: "site", typ: str, desc: "Its node's site."},
	{name: "pool", typ: str, desc: "Its resource pool."}, {name: "folder", typ: i64, desc: "Its folder's id."},
	{name: "tags", typ: slist, desc: "Its tags."}, {name: "status", typ: str, desc: "`running`, `stopped`, `paused`."},
	{name: "template", typ: boo, desc: "A template."}, {name: "cpus", typ: i64, desc: "Its processors."},
	{name: "mem_max", typ: i64, desc: "Bytes."}, {name: "disk_max", typ: i64, desc: "Bytes."},
	{name: "ha", typ: str, desc: "Its HA state; empty — not under HA."},
}
