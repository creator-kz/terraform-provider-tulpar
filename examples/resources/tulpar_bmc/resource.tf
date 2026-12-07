# A server's BMC (Redfish): its password is write-only (Terraform 1.11+ or OpenTofu 1.11+). Its certificate is
# self-signed here: the first apply is refused with the fingerprint the BMC presents — compare it with the BMC's
# certificate page and pin it.
variable "bmc_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "tulpar_bmc" "r650" {
  address             = "10.10.1.7"
  user                = "root"
  tls_fingerprint     = "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"
  node                = "evi07"
  password_wo         = var.bmc_password
  password_wo_version = 1 # raise it to write a new password
}
