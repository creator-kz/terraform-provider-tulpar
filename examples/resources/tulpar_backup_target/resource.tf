# S3 off the site: its secret key is write-only (Terraform 1.11+ or OpenTofu 1.11+) — never in the plan or the state.
variable "s3_secret_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "tulpar_backup_target" "s3" {
  name                  = "s3-dr"
  type                  = "s3"
  node                  = "evi01"
  endpoint              = "https://s3.example.kz"
  bucket                = "tulpar-backup"
  prefix                = "site/dc1"
  access_key            = "TULPARBACKUP"
  immutable_days        = 30
  secret_key_wo         = var.s3_secret_key
  secret_key_wo_version = 1 # raise it to write a new key
}

# A set of removable USB disks plugged into a node.
resource "tulpar_backup_target" "usb" {
  name = "usb1"
  type = "usb"
  node = "evi01"
}

# A tape library; its tapes are kept in media pools.
resource "tulpar_backup_target" "library" {
  name    = "lib1"
  type    = "tape"
  node    = "evi02"
  changer = "auto"
  drives  = ["auto"]
}
