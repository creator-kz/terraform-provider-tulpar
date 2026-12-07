# The multi-controller: the active node and the standbys that may take the role now.
data "tulpar_controllers" "site" {}

output "active" {
  value = data.tulpar_controllers.site.active
}

output "ready_standbys" {
  value = [for r in data.tulpar_controllers.site.rows : r.name if r.role == "standby" && r.fresh]
}
