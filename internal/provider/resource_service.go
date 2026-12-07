// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// A data service's instance (Tulpar 1.34, the capability «services»): PostgreSQL, MariaDB, Redis, Valkey, RabbitMQ,
// Keycloak or OpenBao on VMs of its own — planned by the resolver, pinned into the seed (later instances never move
// it) and deployed by its platform job. An instance is not changed in place: any change replaces it (its VMs and data
// deleted, made anew).

var (
	serviceNameRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,18}[a-z0-9]$`)
	serviceSchemeRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	serviceDBRE     = regexp.MustCompile(`^(local|[a-z][a-z0-9-]{0,18}[a-z0-9])$`)
	serviceHostRE   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

func init() {
	ro := func(name, kind, desc string, sub ...bkField) bkField {
		return bkField{name: name, kind: kind, readOnly: true, desc: desc, sub: sub}
	}
	resources = append(resources, func() resource.Resource {
		return &seedResource{base: needing("services"), typeName: "_service", kind: "services",
			title: "the data service's instance",
			desc: "An instance of a data service — PostgreSQL, MariaDB, Redis, Valkey, RabbitMQ, Keycloak or OpenBao " +
				"— or, since Tulpar 1.35.0, a tool of configuration management (Ansible, Puppet, Jenkins) on VMs of " +
				"its own: planned by the site's resolver (VMs, addresses, hypervisors, VIPs), pinned into " +
				"the seed (later instances never move it) and deployed by its platform job. An instance is not changed " +
				"in place: any change of its attributes replaces it — its VMs and data are deleted and made anew. " +
				"Destroying it confirms its name and deletes its VMs and data; one a Keycloak uses is not deleted. Its " +
				"credentials are read once in the console («Show password») or by `POST /services/{name}/reveal`, " +
				"never by the provider. Needs Tulpar 1.34.0+ and the licence's function «services».",
			prefix: "/", keyRE: serviceNameRE,
			keyDesc: "2–20 lower-case Latin letters, digits and `-`, a letter first. Changing it makes a new instance.",
			keySays: "must be 2–20 lower-case Latin letters, digits and -, a letter first",
			names:   "the instances of the site have one set of names", confirm: true, waits: true,
			fields: append(replaceAll([]bkField{
				{name: "kind", kind: "string", required: true,
					enum: []string{"postgresql", "mariadb", "redis", "valkey", "rabbitmq", "keycloak", "openbao",
						"ansible", "puppet", "jenkins"},
					desc: "The service (`ansible`, `puppet`, `jenkins` — Tulpar 1.35.0+)."},
				{name: "mode", kind: "string", computed: true, enum: []string{"single", "ha"},
					desc: "`single` (one VM) or `ha` (a cluster of its members)."},
				{name: "scheme", kind: "string", computed: true, re: serviceSchemeRE, reSays: "must be a scheme's name",
					desc: "The scheme of an `ha` instance: `patroni` (PostgreSQL), `galera` (MariaDB), `sentinel` or " +
						"`cluster` (Redis, Valkey), `cluster` (RabbitMQ, Keycloak), `raft` (OpenBao), `runners` " +
						"(Ansible)."},
				{name: "members", kind: "int", computed: true, min: 1, max: 7,
					desc: "Its VMs, as the scheme allows: 3 or 5 mostly; Galera 3–7, Keycloak 2–5, a Redis or Valkey " +
						"cluster 6, Ansible's runners 2–3."},
				{name: "size", kind: "object", computed: true, desc: "A member's VM.",
					sub: []bkField{
						{name: "cores", kind: "int", computed: true, min: 1, max: 64, desc: "vCPUs (1–64)."},
						{name: "memory_mb", kind: "int", computed: true, min: 1024, max: 524288,
							desc: "Memory, MiB (1024–524288)."},
						{name: "disk_gb", kind: "int", computed: true, min: 8, max: 16384, desc: "The disk, GB (8–16384)."},
					}},
				{name: "options", kind: "object", computed: true,
					desc: "The kind's options (the others are refused by the site).", sub: []bkField{
						{name: "sync", kind: "bool", desc: "PostgreSQL: synchronous replication."},
						{name: "readonly_vip", kind: "bool", desc: "PostgreSQL: a VIP of the replicas for reads."},
						{name: "max_connections", kind: "int", min: 20, max: 10000,
							desc: "PostgreSQL, MariaDB: connections (20–10000)."},
						{name: "maxmemory_mb", kind: "int", min: 64, max: 524288,
							desc: "Redis, Valkey: the memory it keeps, MiB."},
						{name: "persistence", kind: "string", enum: []string{"rdb", "aof", "none"},
							desc: "Redis, Valkey: `rdb`, `aof` or `none`."},
						{name: "database", kind: "string", re: serviceDBRE,
							reSays: "must be local or a PostgreSQL instance's name",
							desc:   "Keycloak: its database — `local` (a single VM's) or a PostgreSQL instance."},
						{name: "hostname", kind: "string", re: serviceHostRE, reSays: "must be a DNS name in lower case",
							desc: "Keycloak: the name it answers."},
						{name: "unseal", kind: "string", enum: []string{"shamir", "static"},
							desc: "OpenBao: `shamir` (keys given once) or `static`."},
						{name: "autosign", kind: "bool",
							desc: "Puppet: the agents' certificates are signed by the site's password."},
						{name: "agents", kind: "int", min: 0, max: 5, desc: "Jenkins: its build agents (0–5)."},
						{name: "agent_size", kind: "object", desc: "Jenkins: an agent's VM.", sub: []bkField{
							{name: "cores", kind: "int", min: 1, max: 64, desc: "vCPUs (1–64)."},
							{name: "memory_mb", kind: "int", min: 1024, max: 524288,
								desc: "Memory, MiB (1024–524288)."},
							{name: "disk_gb", kind: "int", min: 8, max: 16384, desc: "The disk, GB (8–16384)."},
						}},
					}},
			}),
				ro("ips", "list", "Its members' addresses."),
				ro("vmids", "ints", "Its members' VMIDs."),
				ro("nodes", "list", "Its members' hypervisors."),
				ro("vip", "string", "The VIP of an `ha` instance."),
				ro("ro_vip", "string", "PostgreSQL: the replicas' VIP (`readonly_vip`)."),
				ro("endpoint", "string", "The address clients use."),
				ro("version", "string", "The service's version."),
				ro("connections", "objects", "How clients connect (no passwords).",
					ro("title", "string", "What it is."), ro("value", "string", "The address or the URI.")),
				ro("credentials", "objects", "Its credentials — titles, not values.",
					ro("id", "string", "The credential."), ro("title", "string", "What it is."),
					ro("user", "string", "Its user.")),
			),
		}
	})
}
