# The database VMs on different nodes; each member is put under HA by the group.
resource "tulpar_availability_group" "db" {
  cluster     = "c1"
  name        = "db"
  policy      = "apart"
  members     = { tags = ["db"] }
  description = "Database replicas"
}
