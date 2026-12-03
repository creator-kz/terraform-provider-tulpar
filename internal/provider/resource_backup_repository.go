// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var (
	bkNodeRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
	bkPathRE = regexp.MustCompile(`^/[A-Za-z0-9_./-]{1,200}$`)
	bkDevRE  = regexp.MustCompile(`^/dev/[A-Za-z0-9_./:-]{1,200}$`)
)

func init() {
	resources = append(resources, func() resource.Resource {
		return &backupResource{base: needing("backup"), typeName: "_backup_repository", kind: "repositories",
			title: "the backup repository",
			desc: "A backup repository of the own backup: a storage EVI's backup jobs write to (a node's directory, " +
				"NFS, SMB or an iSCSI/FC LUN), from which the copy policies take the backups further. It is not " +
				"deleted while a copy policy or a restore test names it. Needs the licence's function «backup».",
			fields: []bkField{
				{name: "type", kind: "string", required: true, replace: true, enum: []string{"dir", "nfs", "smb", "lun"},
					desc: "`dir` (a node's directory), `nfs`, `smb` or `lun`."},
				{name: "node", kind: "string", re: bkNodeRE, reSays: "must be a node's name",
					desc: "The node of a `dir` or `lun` repository."},
				{name: "path", kind: "string", re: bkPathRE, reSays: "must be an absolute path",
					desc: "The directory of a `dir` repository: `/srv/backup`."},
				{name: "server", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,253}$`),
					reSays: "must be a host name or an address", desc: "The NFS or SMB server."},
				{name: "export", kind: "string", re: regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,200}$`),
					reSays: "must be an absolute path", desc: "The NFS export: `/export/backup`."},
				{name: "options", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_.,=-]{1,200}$`),
					reSays: "must be mount options: vers=4.2,soft", desc: "NFS mount options."},
				{name: "share", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_.$ -]{1,80}$`),
					reSays: "must be a share's name", desc: "The SMB share."},
				{name: "username", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`),
					reSays: "must be a user's name", desc: "The SMB user."},
				{name: "domain", kind: "string", re: regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`),
					reSays: "must be a domain's name", desc: "The SMB user's domain."},
				{name: "device", kind: "string", re: bkDevRE, reSays: "must be a device under /dev",
					desc: "The LUN's device: `/dev/disk/by-id/…`."},
				{name: "nodes", kind: "list", re: bkNodeRE, reSays: "must be a node's name",
					desc: "The nodes that use it (none — every node of a shared storage)."},
			},
			secret: &bkSecret{attr: "password_wo", version: "password_wo_version", onlyType: "smb",
				desc: "The SMB user's password."},
		}
	})
}
