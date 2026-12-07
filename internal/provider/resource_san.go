// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The SAN of the site (Tulpar 1.34, the capability «san»): LUNs attached as shared LVM storage and iSCSI targets —
// entries of the seed's `storage` that the component «SAN and multipath» applies (its platform job, waited for). A
// removal takes the entry out of the seed only: the storage, its data and the iSCSI sessions stay (the component adds,
// it never removes) — the provider says so as a warning.

var (
	sanWWIDRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{5,127}$`)
	sanAliasRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	sanVGRE      = regexp.MustCompile(`^[A-Za-z0-9_+][A-Za-z0-9_.+-]{0,126}$`)
	sanStorageRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,62}[a-z0-9]$`)
	sanTargetRE  = regexp.MustCompile(`^(iqn\.[0-9]{4}-[0-9]{2}\.[a-z0-9][a-z0-9.-]*(:[^\s]{1,200})?|eui\.[0-9a-fA-F]{16}` +
		`|naa\.[0-9a-fA-F]{16,32}|portal-[0-9A-Fa-f.:\[\]]{2,60})$`)
	sanChapUserRE = regexp.MustCompile(`^[A-Za-z0-9._@:-]{1,64}$`)
	sanSecretRE   = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	sanNodeRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
)

const (
	sanNeeds   = " Needs Tulpar 1.34.0+ and the licence's function «san»."
	sanRemoved = "Removed from the seed only"
)

func init() {
	resources = append(resources,
		func() resource.Resource {
			return &seedResource{base: needing("san"), typeName: "_san_lun", kind: "luns", title: "the SAN LUN",
				desc: "A LUN of the SAN attached as shared LVM storage of a cluster, with the console's checks: its " +
					"cluster's nodes (`nodes`) see it, the seed has it not yet, it is not a boot LUN, it is empty " +
					"(`create = true` makes the volume group on it) or has a volume group ready (`vg`); the storage's " +
					"name is free. The component «SAN and multipath» applies it. A LUN is not changed in place: any " +
					"change replaces the resource — and destroying it removes it from the seed only (the storage, the " +
					"volume group and the data stay: a new one on the same LUN takes `create = false` and that " +
					"`vg`)." + sanNeeds,
				prefix: "/san/", key: "wwid", keyRE: sanWWIDRE, keySays: "must be the LUN's WWID in lower case",
				keyDesc: "The LUN's WWID as the nodes report it, in lower case (`tulpar_san_luns` lists them). " +
					"Changing it makes a new LUN.",
				names: "a LUN's alias, volume group and storage are its own", waits: true, deleteSays: sanRemoved,
				fields: replaceAll([]bkField{
					{name: "cluster", kind: "string", computed: true, re: vdiClusterRE, reSays: "must be a cluster's name",
						desc: "The cluster whose nodes share it (the controller's cluster)."},
					{name: "alias", kind: "string", required: true, re: sanAliasRE,
						reSays: "must be up to 31 lower-case Latin letters, digits and -, a letter first",
						desc:   "Its multipath alias: up to 31 lower-case Latin letters, digits and `-`."},
					{name: "vg", kind: "string", required: true, re: sanVGRE,
						reSays: "must be an LVM volume group's name", desc: "The volume group on it."},
					{name: "storage_id", kind: "string", required: true, re: sanStorageRE,
						reSays: "must be a storage's name: lower-case Latin letters, digits, -, _ and .",
						desc:   "The shared storage's name the cluster gets."},
					{name: "nodes", kind: "set", computed: true, emptyMeansAll: true, re: sanNodeRE,
						reSays: "must be a node's name",
						desc:   "The nodes that use it (every node of the cluster — leave it out)."},
					{name: "content", kind: "set", required: true, enum: []string{"images", "rootdir"},
						desc: "What it keeps: `images` (VMs' disks), `rootdir` (containers' disks)."},
					{name: "create", kind: "bool", computed: true,
						desc: "Make the volume group on the empty LUN (destroying its emptiness: the provider confirms " +
							"with the LUN's WWID)."},
					{name: "snapshot", kind: "bool", computed: true,
						desc: "Snapshots as volume chains (`snapshot-as-volume-chain`)."},
				}),
				prepare: func(name string, body map[string]any) {
					if body["create"] == true {
						body["confirm"] = name // the configuration's create = true is the confirmation
					}
				},
			}
		},
		func() resource.Resource {
			return &seedResource{base: needing("san"), typeName: "_san_iscsi_target", kind: "iscsi-targets",
				title: "the iSCSI target",
				desc: "An iSCSI target the nodes log in to: its portals, the nodes (every node — leave them out) and " +
					"CHAP. Changed whole under `If-Match`, applied by the component «SAN and multipath». Destroying " +
					"it removes it from the seed only: the nodes' sessions and the data stay." + sanNeeds,
				prefix: "/san/", key: "key", keyRE: sanTargetRE,
				keySays: "must be an IQN (iqn.…, eui.…, naa.…) or portal-<the first portal>",
				keyDesc: "The target's IQN (`iqn.2026-01.kz.example:name`, `eui.…`, `naa.…`), or " +
					"`portal-<its first portal>` for every target of its portals. Changing it makes a new target.",
				names: "a target's IQN and portals are its own", waits: true, deleteSays: sanRemoved,
				flatten: flattenChap,
				fields: []bkField{
					{name: "portals", kind: "list", required: true, portal: true, unique: true, minItems: 1,
						desc: "Its portals, in their order: `IP` or `IP:port` (`[IPv6]:port`); the port 3260 is left " +
							"out."},
					{name: "nodes", kind: "set", computed: true, emptyMeansAll: true, re: sanNodeRE,
						reSays: "must be a node's name",
						desc:   "The nodes that log in to it (every node of the site — leave it out)."},
					{name: "chap_user", kind: "string", re: sanChapUserRE,
						reSays: "must be up to 64 Latin letters, digits and . _ @ : -",
						desc:   "CHAP's user (with `chap_secret`)."},
					{name: "chap_secret", kind: "string", re: sanSecretRE,
						reSays: "must be a secret's name: lower-case Latin letters, digits and _, a letter first",
						desc: "The name of the secret of Tulpar's secrets that keeps CHAP's password (one of Tulpar's " +
							"own, or one another function keeps — `k8s_ingress_auth_*`, `backup_*`, `bmc_*` — is " +
							"refused)."},
				},
				inline: &bkInline{attr: "chap_password_wo", version: "chap_password_wo_version", field: "chap_password",
					set: "password_set", desc: "CHAP's password (12–128 printable ASCII characters), kept in the " +
						"secret `chap_secret`."},
			}
		},
	)
}

// replaceAll: an object that is not changed in place — any field's change replaces it.
func replaceAll(fields []bkField) []bkField {
	for i := range fields {
		fields[i].replace = true
	}
	return fields
}

// flattenChap: a target's `chap` {user, secret, password_set} as the resource's fields.
func flattenChap(got map[string]any) {
	chap, _ := got["chap"].(map[string]any)
	got["chap_user"], got["chap_secret"], got["password_set"] = chap["user"], chap["secret"], chap["password_set"]
}

// sanPortal is a portal as the site keeps it (Tulpar's `portal()`): the address, the port only when not 3260 (an
// IPv6 address with a port in brackets); "" — not a portal.
func sanPortal(raw string) string {
	host, port := raw, ""
	switch {
	case strings.HasPrefix(raw, "["):
		end := strings.Index(raw, "]")
		if end < 0 {
			return ""
		}
		host, port = raw[1:end], strings.TrimPrefix(raw[end+1:], ":")
		if rest := raw[end+1:]; rest != "" && !strings.HasPrefix(rest, ":") {
			return ""
		}
	case strings.Count(raw, ":") == 1:
		host, port, _ = strings.Cut(raw, ":")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return ""
		}
		if n != 3260 {
			if ip.To4() == nil {
				return "[" + ip.String() + "]:" + port
			}
			return ip.String() + ":" + port
		}
	}
	return ip.String()
}

// portalList validates each portal of a list as the site keeps it.
type portalList struct{}

func (portalList) Description(context.Context) string {
	return "each item IP or IP:port, as the site keeps it (the port 3260 left out)"
}
func (v portalList) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (portalList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for i, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() || s.IsNull() {
			continue
		}
		switch canon := sanPortal(s.ValueString()); {
		case canon == "":
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Bad portal",
				fmt.Sprintf("%q is not a portal: IP or IP:port ([IPv6]:port)", s.ValueString()))
		case canon != s.ValueString():
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Write the portal as the site keeps it",
				fmt.Sprintf("%q: the site keeps it as %q — write that.", s.ValueString(), canon))
		}
	}
}
