# Who may take the office desktops: the accounting group of the corp directory and one EVI account.
resource "tulpar_vdi_entitlement" "office" {
  to       = "pool:${tulpar_vdi_pool.office.name}"
  subjects = ["group:accounting@corp", "user:auditor@evi"]
}
