# Two RDS servers of the cluster share the published applications' sessions.
resource "tulpar_vdi_farm" "rds" {
  name         = "rds"
  cluster      = "c1"
  hosts        = [401, 402]
  max_sessions = 40
}
