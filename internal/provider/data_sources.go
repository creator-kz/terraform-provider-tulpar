// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "sites", desc: "The sites of the platform.", path: "/sites", paged: true,
			items: "sites", fields: []field{
				{name: "id", typ: str, desc: "The site's name."}, {name: "title", typ: str},
				{name: "clusters", typ: slist, desc: "Its clusters."}, {name: "nodes", typ: i64, desc: "Its nodes."}}}),
		newList(listSpec{typeName: "clusters", desc: "The clusters of the platform.", path: "/clusters", paged: true,
			items: "clusters", fields: []field{
				{name: "id", typ: str, desc: "The cluster's name."}, {name: "sites", typ: slist},
				{name: "nodes", typ: i64}, {name: "nodes_online", typ: i64}, {name: "quorate", typ: boo}}}),
		newList(listSpec{typeName: "nodes", desc: "The nodes, all or of one cluster.", path: "/nodes", paged: true,
			args:  []arg{{name: "cluster", desc: "Only this cluster's nodes."}},
			items: "nodes", fields: []field{
				{name: "name", from: "id", typ: str}, {name: "cluster", typ: str}, {name: "site", typ: str},
				{name: "ip", typ: str}, {name: "status", typ: str}, {name: "cpus", typ: i64},
				{name: "mem_total", typ: i64, desc: "Bytes."}, {name: "maintenance", typ: boo},
				{name: "controller", typ: boo, desc: "A controller of the platform."}}}),
		newList(listSpec{typeName: "storages", desc: "The storages of the nodes.", path: "/storages", paged: true,
			args:  []arg{{name: "cluster", desc: "Only this cluster's."}, {name: "node", desc: "Only this node's."}},
			items: "storages", fields: []field{
				{name: "id", typ: str}, {name: "cluster", typ: str}, {name: "node", typ: str}, {name: "site", typ: str},
				{name: "storage", typ: str}, {name: "type", typ: str}, {name: "shared", typ: boo},
				{name: "status", typ: str}, {name: "used", typ: i64, desc: "Bytes."},
				{name: "total", typ: i64, desc: "Bytes."},
				{name: "content", typ: slist, desc: "What it keeps: images, rootdir, iso, vztmpl, import…"}}}),
		newList(listSpec{typeName: "storage_content", desc: "What a storage of a node keeps: images, ISO images, " +
			"cloud images (import), container templates.", path: "/storages/{cluster}/{node}/{storage}/content",
			args: []arg{{name: "cluster", inPath: true}, {name: "node", inPath: true}, {name: "storage", inPath: true},
				{name: "content", desc: "Only this kind: iso, import, vztmpl, images, rootdir, backup."}},
			items: "files", fields: []field{
				{name: "volid", typ: str, desc: "The volume's id, as a VM's source takes it."},
				{name: "content", typ: str}, {name: "size", typ: i64, desc: "Bytes."}, {name: "format", typ: str},
				{name: "vmid", typ: str}, {name: "notes", typ: str}}}),
		newList(listSpec{typeName: "vms", desc: "The VMs and templates the application sees.", path: "/vms",
			paged: true, args: []arg{{name: "cluster"}, {name: "name"}, {name: "pool"},
				{name: "template", isBool: true, desc: "true — only templates, false — only VMs."}},
			items: "vms", fields: guestFields}),
		newList(listSpec{typeName: "containers", desc: "The containers the application sees.", path: "/containers",
			paged: true, args: []arg{{name: "cluster"}, {name: "name"}, {name: "pool"},
				{name: "template", isBool: true}},
			items: "containers", fields: guestFields}),
		newList(listSpec{typeName: "networks", desc: "The VNets of SDN in the clusters.", path: "/networks",
			paged: true, args: []arg{{name: "cluster"}},
			items: "networks", fields: []field{
				{name: "id", typ: str}, {name: "cluster", typ: str}, {name: "zone", typ: str}, {name: "vnet", typ: str},
				{name: "tag", typ: i64}, {name: "subnets", typ: slist}}}),
		newList(listSpec{typeName: "roles", desc: "The roles of the platform.", path: "/roles",
			items: "roles", fields: []field{
				{name: "name", typ: str}, {name: "title", typ: str}, {name: "privileges", typ: slist},
				{name: "builtin", typ: boo}}}),
		newList(listSpec{typeName: "privileges", desc: "The privileges of the API's operations a role may hold.",
			path: "/privileges", from: "operations",
			items: "privileges", fields: []field{
				{name: "id", typ: str}, {name: "title", typ: str}, {name: "description", typ: str},
				{name: "global", typ: boo, desc: "Only a binding at «/» grants it."}}}),
	)
}

var guestFields = []field{
	{name: "id", typ: str, desc: "«cluster/vmid»."}, {name: "cluster", typ: str}, {name: "vmid", typ: i64},
	{name: "name", typ: str}, {name: "node", typ: str}, {name: "site", typ: str}, {name: "pool", typ: str},
	{name: "folder", typ: i64}, {name: "tags", typ: slist}, {name: "status", typ: str},
	{name: "template", typ: boo}, {name: "cpus", typ: i64}, {name: "mem_max", typ: i64, desc: "Bytes."},
	{name: "disk_max", typ: i64, desc: "Bytes."}, {name: "ha", typ: str},
}
