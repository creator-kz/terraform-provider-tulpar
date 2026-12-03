// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// VDI's objects (Tulpar 1.33, the capability «vdi»): pools of desktops, RDS farms and their published applications,
// groups of physical stations, thin clients' policies and entitlements — entries of the site's seed that the console's
// VDI service applies within a minute. The API changes them in the console's process, with the console's checks.
// The patterns are the seed's, narrowed to what the site keeps as written (no spaces around a title, a MAC address in
// lower case with colons): a value the site would rewrite could never be read back as planned.

var (
	vdiNameRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	vdiTargetRE  = regexp.MustCompile(`^(pool|farm|app|station):[a-z][a-z0-9-]{0,30}$`)
	vdiClusterRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	vdiNodeRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
	// a title of up to 80 characters: no control characters or angle brackets, no spaces at its ends
	vdiTitleRE   = regexp.MustCompile(`^[^<>\s\p{Z}\x00-\x1f\x7f](?:[^<>\x00-\x1f\x7f]{0,78}[^<>\s\p{Z}\x00-\x1f\x7f])?$`)
	vdiProgramRE = regexp.MustCompile(`^[^"\s\p{Z}\x00-\x1f\x7f](?:[^"\x00-\x1f\x7f]{0,258}[^"\s\p{Z}\x00-\x1f\x7f])?$`)
	vdiSubjectRE = regexp.MustCompile(`^(?:user:[^\s:/@\x00-\x1f\x7f]{1,256}|group:[^\s@\x00-\x1f\x7f][^@\x00-\x1f\x7f]{0,255})` +
		`@[a-z][a-z0-9_-]{0,31}$`)
	vdiIPv4RE = regexp.MustCompile(`^(25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])){3}$`)
)

const (
	vdiNameDesc = "Up to 31 lower-case Latin letters, digits and `-`, a letter first."
	vdiNameSays = "must be up to 31 lower-case Latin letters, digits and -, a letter first"
	vdiTakenBy  = "the pools, farms, applications and station groups of the site share one set of names"
	vdiNeeds    = " Needs Tulpar 1.33.0+ and the licence's function «vdi»."
)

var vdiTitle = bkField{name: "title", kind: "string", re: vdiTitleRE,
	reSays: "must be up to 80 characters: no < >, no spaces at its ends", desc: "The name users see (up to 80 characters)."}

func vdiCluster(desc string) bkField {
	return bkField{name: "cluster", kind: "string", required: true, re: vdiClusterRE, reSays: "must be a cluster's name",
		desc: desc}
}

// vdiResource: a VDI object of the seed keyed by its name.
func vdiResource(typeName, kind, title, desc string, fields []bkField, more ...func(*seedResource)) func() resource.Resource {
	return func() resource.Resource {
		r := &seedResource{base: needing("vdi"), typeName: typeName, kind: kind, title: title, desc: desc + vdiNeeds,
			prefix: "/vdi/", keyRE: vdiNameRE, keyDesc: vdiNameDesc + " Changing it makes a new object.",
			keySays: vdiNameSays, names: vdiTakenBy, fields: fields}
		for _, f := range more {
			f(r)
		}
		return r
	}
}

func init() {
	resources = append(resources,
		vdiResource("_vdi_pool", "pools", "the VDI pool",
			"A pool of desktops: `automated` — clones of a template that the console's VDI service makes and deletes, "+
				"`manual` — VMs of the cluster as they are. Destroying it confirms its name; an automated pool is "+
				"deleted only without desktops (purge it in the console or `POST /vdi/pools/{name}/purge` first).",
			vdiPoolFields(), func(r *seedResource) { r.confirm, r.check = true, checkVdiPool }),
		vdiResource("_vdi_farm", "farms", "the RDS farm",
			"A farm of RDS servers (VMs of the cluster) for published applications and sessions. It is deleted "+
				"only without applications.",
			[]bkField{
				vdiCluster("The cluster of its servers."),
				{name: "hosts", kind: "ints", required: true, min: 100, max: 999999999, unique: true, minItems: 1,
					desc: "Its RDS servers (their VMIDs)."},
				vdiTitle,
				{name: "max_sessions", kind: "int", computed: true, min: 1, max: 1000, desc: "Sessions per server."},
				{name: "enabled", kind: "bool", computed: true, desc: "false — users get none of its sessions."},
			}),
		vdiResource("_vdi_app", "apps", "the published application",
			"An application of an RDS farm published to users (RemoteApp); its entitlements go with it.",
			[]bkField{
				{name: "farm", kind: "string", required: true, re: vdiNameRE, reSays: "must be a farm's name",
					desc: "The farm that runs it (`tulpar_vdi_farm`'s `name`)."},
				{name: "program", kind: "string", required: true, re: vdiProgramRE,
					reSays: "must be up to 260 characters: no quotes, no spaces at its ends",
					desc:   "A RemoteApp alias (`||winword`) or the program's path on the farm's servers."},
				{name: "args", kind: "string", re: vdiProgramRE,
					reSays: "must be up to 260 characters: no quotes, no spaces at its ends",
					desc:   "The program's arguments."},
				vdiTitle,
				{name: "enabled", kind: "bool", computed: true, desc: "false — users do not see it."},
			}),
		vdiResource("_vdi_station_group", "station-groups", "the station group",
			"A group of physical workstations that users reach over RDP through the console's RDP gateway; its "+
				"entitlements go with it.",
			vdiStationFields()),
		vdiResource("_vdi_client_policy", "client-policies", "the client policy",
			"What a managed thin client does: its protocols, a target it opens at once (a kiosk), USB, the clipboard, "+
				"sound, screens, idleness, keyboards. When it is deleted its clients move to the default policy (the "+
				"default policy itself is not deleted).",
			vdiPolicyFields()),
		func() resource.Resource {
			return &seedResource{base: needing("vdi"), typeName: "_vdi_entitlement", kind: "entitlements",
				title: "the VDI entitlement", prefix: "/vdi/", key: "to", keyRE: vdiTargetRE, noExisting: true,
				keyDesc: "What it gives: `pool:<name>`, `farm:<name>`, `app:<name>` or `station:<group>`; changing " +
					"it makes a new entitlement.",
				keySays: "must be pool:, farm:, app: or station: and a name",
				desc: "Who may use a pool, a farm, an application or a station group: one entitlement per target, its " +
					"subjects whole." + vdiNeeds,
				check: checkVdiEntitlement,
				fields: []bkField{{name: "subjects", kind: "list", required: true, re: vdiSubjectRE, unique: true,
					minItems: 1, reSays: "must be user:<login>@<directory> or group:<group>@<directory>",
					desc: "`user:<login>@<directory>` and `group:<group>@<directory>`; EVI's own accounts — " +
						"`@evi`, the system's — `@pam`."}},
			}
		})
}

func vdiPoolFields() []bkField {
	return []bkField{
		vdiCluster("The cluster of its VMs."),
		{name: "type", kind: "string", required: true, replace: true, enum: []string{"automated", "manual"},
			desc: "`automated` or `manual`; changing it makes a new pool."},
		{name: "protocols", kind: "list", required: true, re: regexp.MustCompile(`^(spice|html5|rdp)$`),
			reSays: "must be spice, html5 or rdp", unique: true, minItems: 1,
			desc: "How users connect: `spice`, `html5` (in the browser), `rdp`."},
		vdiTitle,
		{name: "assignment", kind: "string", computed: true, enum: []string{"floating", "dedicated"},
			desc: "`floating` — any free desktop, `dedicated` — a user keeps theirs."},
		{name: "enabled", kind: "bool", computed: true, desc: "false — users get none of its desktops."},
		{name: "idle_power", kind: "string", computed: true, enum: []string{"on", "off", "suspend"},
			desc: "Free desktops after `idle_after_min`: kept `on`, turned `off` or `suspend`ed."},
		{name: "idle_after_min", kind: "int", computed: true, min: 0, max: 10080,
			desc: "Minutes a desktop stays free before `idle_power`."},
		{name: "nodes", kind: "list", re: vdiNodeRE, reSays: "must be a node's name", unique: true, minItems: 1,
			desc: "The nodes its desktops run on (left out — any of the cluster)."},
		{name: "template", kind: "int", min: 100, max: 999999999,
			desc: "An automated pool's template: its VMID (`data.tulpar_vm`'s `vmid`)."},
		{name: "clone", kind: "string", computed: true, enum: []string{"linked", "full"},
			desc: "An automated pool's clones: `linked` or `full`."},
		{name: "storage", kind: "string", re: regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`),
			reSays: "must be a storage's name", desc: "Where full clones go (with `clone = \"full\"`)."},
		{name: "naming", kind: "string", computed: true,
			re:     regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}\{n\}[a-z0-9-]{0,10}$`),
			reSays: "must be lower-case Latin letters, digits and -, a letter first, with {n} where the number goes",
			desc:   "An automated pool's VM names: `{n}` — the desktop's number (the site's default — `<name>-{n}`)."},
		{name: "max", kind: "int", computed: true, min: 1, max: 2000, desc: "An automated pool's most desktops."},
		{name: "min", kind: "int", computed: true, min: 0, max: 2000, desc: "An automated pool's fewest desktops."},
		{name: "spare", kind: "int", computed: true, min: 0, max: 500,
			desc: "An automated pool's free desktops kept ready."},
		{name: "refresh", kind: "string", computed: true, enum: []string{"on_logoff", "never"},
			keepUnless: []string{"assignment"},
			desc: "`on_logoff` — a floating automated pool's desktop is made anew after its user leaves; `never`. " +
				"Left out, it follows the assignment: `on_logoff` for a floating pool, `never` otherwise."},
		{name: "vms", kind: "ints", min: 100, max: 999999999, unique: true, minItems: 1,
			desc: "A manual pool's VMs: their VMIDs."},
		{name: "vmid_start", kind: "int", readOnly: true, keepUnless: []string{"cluster"},
			desc: "An automated pool's first VMID: the site gives the pool a block of free numbers."},
	}
}

func vdiStationFields() []bkField {
	host := []bkField{
		{name: "name", kind: "string", required: true, re: regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`),
			reSays: "must be lower-case Latin letters, digits and -", desc: "The station's name."},
		{name: "address", kind: "string", required: true,
			re:     regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9.-]{0,252}|[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7})$`),
			reSays: "must be an IP address or a host name, without a port", desc: "Its IP address or name."},
		{name: "port", kind: "int", min: 1, max: 65535, desc: "Its RDP port (left out — the group's)."},
		{name: "mac", kind: "string", re: regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`),
			reSays: "must be a MAC address in lower case with colons (00:11:22:aa:bb:cc)",
			desc:   "Its MAC address, for Wake-on-LAN."},
		{name: "owner", kind: "string",
			re:     regexp.MustCompile(`^[^\s:/@\x00-\x1f\x7f]{1,256}@[a-z][a-z0-9_-]{0,31}$`),
			reSays: "must be <login>@<directory>", desc: "Its user in a dedicated group: `<login>@<directory>`."},
		{name: "enabled", kind: "bool", falseOnly: true,
			desc: "`false` — the station is not given to users; left out, it is."},
	}
	return []bkField{
		{name: "hosts", kind: "objects", required: true, sub: host, minItems: 1, desc: "Its stations."},
		vdiTitle,
		{name: "assignment", kind: "string", computed: true, enum: []string{"floating", "dedicated"},
			desc: "`floating` — any free station, `dedicated` — each to its `owner`."},
		{name: "port", kind: "int", computed: true, min: 1, max: 65535, desc: "The stations' RDP port."},
		{name: "sso", kind: "bool", computed: true,
			desc: "The station gets the user's VDI sign-in; false — the station asks for its own."},
		{name: "enabled", kind: "bool", computed: true, desc: "false — users get none of its stations."},
		{name: "wake", kind: "object", desc: "Wake-on-LAN of its stations that have `mac`.", sub: []bkField{
			{name: "broadcast", kind: "string", required: true, re: vdiIPv4RE, reSays: "must be an IPv4 address",
				desc: "The stations' subnet's broadcast address (a router must pass it)."},
			{name: "port", kind: "int", min: 1, max: 65535, desc: "The UDP port (left out — 9)."},
			{name: "wait_s", kind: "int", min: 10, max: 600,
				desc: "Seconds to wait for a woken station (left out — 90)."},
		}},
	}
}

func vdiPolicyFields() []bkField {
	return []bkField{
		vdiTitle,
		{name: "protocols", kind: "list", computed: true, re: regexp.MustCompile(`^(spice|rdp)$`),
			reSays: "must be spice or rdp", unique: true, minItems: 1, desc: "The protocols it allows."},
		{name: "autoconnect", kind: "string", computed: true,
			re:     regexp.MustCompile(`^$|^(pool|farm|app|station):[a-z][a-z0-9-]{0,30}$`),
			reSays: "must be empty or pool:, farm:, app: or station: and a name",
			desc:   "A target its clients open at once (`pool:office`); empty — the menu."},
		{name: "usb", kind: "bool", computed: true, desc: "USB devices passed to the desktop."},
		{name: "clipboard", kind: "bool", computed: true, desc: "The shared clipboard."},
		{name: "audio", kind: "bool", computed: true, desc: "Sound."},
		{name: "fullscreen", kind: "bool", computed: true, desc: "The desktop on the whole screen."},
		{name: "multimon", kind: "bool", computed: true, desc: "Every monitor."},
		{name: "idle_logout_min", kind: "int", computed: true, min: 0, max: 1440,
			desc: "Minutes of idleness before the client signs out (0 — never)."},
		{name: "on_disconnect", kind: "string", computed: true, enum: []string{"menu", "logout"},
			desc: "After a disconnect: the `menu` or `logout`."},
		{name: "rdp_cert", kind: "string", computed: true, enum: []string{"ignore", "verify"},
			desc: "An RDP server's certificate: `ignore` or `verify`."},
		{name: "keyboard", kind: "string", computed: true, re: regexp.MustCompile(`^[a-z]{2,8}(,[a-z]{2,8}){0,3}$`),
			reSays: "must be layouts' codes separated by commas", desc: "Keyboard layouts (`us,ru`)."},
	}
}

func cfgString(ctx context.Context, cfg getter, name string, diags *diag.Diagnostics) types.String {
	var v types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root(name), &v)...)
	return v
}

// cfgGiven: the configuration gives a field (a string's, a number's or a list's).
func cfgGiven(ctx context.Context, cfg getter, f bkField, diags *diag.Diagnostics) bool {
	switch f.kind {
	case "int":
		var v types.Int64
		diags.Append(cfg.GetAttribute(ctx, path.Root(f.name), &v)...)
		return !v.IsNull()
	case "list", "ints":
		var v types.List
		diags.Append(cfg.GetAttribute(ctx, path.Root(f.name), &v)...)
		return !v.IsNull()
	}
	return !cfgString(ctx, cfg, f.name, diags).IsNull()
}

// checkVdiPool: what the site would change on its own is refused before the plan — an automated pool's fields on a
// manual one and the other way round, a refresh a dedicated desktop or a manual pool cannot have, a storage of linked
// clones.
func checkVdiPool(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	typ := cfgString(ctx, cfg, "type", diags)
	if typ.IsUnknown() || typ.IsNull() {
		return
	}
	given := map[string]bool{}
	for _, f := range vdiPoolFields() {
		switch f.name {
		case "template", "clone", "storage", "naming", "max", "min", "spare", "vms":
			given[f.name] = cfgGiven(ctx, cfg, f, diags)
		}
	}
	refresh := cfgString(ctx, cfg, "refresh", diags).ValueString()
	if typ.ValueString() == "manual" {
		for _, n := range []string{"template", "clone", "storage", "naming", "max", "min", "spare"} {
			if given[n] {
				diags.AddAttributeError(path.Root(n), "Not for a manual pool",
					n+" is an automated pool's; a manual pool takes vms.")
			}
		}
		if !given["vms"] {
			diags.AddAttributeError(path.Root("vms"), "A manual pool needs vms", "Name its VMs: their VMIDs.")
		}
		if refresh == "on_logoff" {
			diags.AddAttributeError(path.Root("refresh"), "Not for a manual pool",
				"refresh = on_logoff is an automated floating pool's: a manual pool's VMs are not made anew.")
		}
	} else {
		if given["vms"] {
			diags.AddAttributeError(path.Root("vms"), "Not for an automated pool",
				"vms are a manual pool's; an automated pool clones its template.")
		}
		if !given["template"] {
			diags.AddAttributeError(path.Root("template"), "An automated pool needs a template",
				"Give the template's VMID.")
		}
	}
	if refresh == "on_logoff" && cfgString(ctx, cfg, "assignment", diags).ValueString() == "dedicated" {
		diags.AddAttributeError(path.Root("refresh"), "Not with a dedicated assignment",
			"refresh = on_logoff is a floating pool's: a dedicated desktop keeps its user's work.")
	}
	if given["storage"] && cfgString(ctx, cfg, "clone", diags).ValueString() != "full" {
		diags.AddAttributeError(path.Root("storage"), "Only for full clones",
			`storage goes with clone = "full": a linked clone lies by its template.`)
	}
}

// checkVdiEntitlement: the site reads EVI's own accounts as «@evi» — the directory's other, internal name would never
// be read back as written.
func checkVdiEntitlement(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	var subjects types.List
	diags.Append(cfg.GetAttribute(ctx, path.Root("subjects"), &subjects)...)
	if subjects.IsNull() || subjects.IsUnknown() {
		return
	}
	for i, e := range subjects.Elements() {
		s, ok := e.(types.String)
		if ok && !s.IsUnknown() && strings.HasSuffix(s.ValueString(), "@pve") {
			diags.AddAttributeError(path.Root("subjects").AtListIndex(i), "Write EVI's accounts as @evi",
				"The site reads EVI's own accounts as <login>@evi: "+strings.TrimSuffix(s.ValueString(), "@pve")+"@evi.")
		}
	}
}
