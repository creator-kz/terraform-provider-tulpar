# Two portals of the array for two nodes, with CHAP: its password is write-only (Terraform 1.11+ or OpenTofu 1.11+).
variable "chap_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "tulpar_san_iscsi_target" "array" {
  key                      = "iqn.2026-11.kz.example:array.san1"
  portals                  = ["10.50.0.10", "10.51.0.10"]
  nodes                    = ["evi05", "evi06"]
  chap_user                = "tulpar"
  chap_secret              = "iscsi_chap_san1"
  chap_password_wo         = var.chap_password
  chap_password_wo_version = 1 # raise it to write a new password
}
