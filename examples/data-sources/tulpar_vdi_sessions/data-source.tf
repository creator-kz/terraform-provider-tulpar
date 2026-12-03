# Who works on the RDS farm now.
data "tulpar_vdi_sessions" "rds" {
  farm = "rds"
}

output "rds_users" {
  value = distinct([for s in data.tulpar_vdi_sessions.rds.sessions : s.user])
}
