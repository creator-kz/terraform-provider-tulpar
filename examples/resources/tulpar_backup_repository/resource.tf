# An NFS share EVI's backup jobs write to; the copy policies take the backups further from it.
resource "tulpar_backup_repository" "nas" {
  name    = "bk-nas"
  type    = "nfs"
  server  = "10.10.0.5"
  export  = "/export/backup"
  options = "vers=4.2"
}

# An SMB share: its password is write-only (Terraform 1.11+ or OpenTofu 1.11+) — never in the plan or the state.
variable "smb_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "tulpar_backup_repository" "smb" {
  name                = "bk-smb"
  type                = "smb"
  server              = "fs01.corp.local"
  share               = "backup"
  username            = "svc-backup"
  domain              = "CORP"
  password_wo         = var.smb_password
  password_wo_version = 1 # raise it to write a new password
}
