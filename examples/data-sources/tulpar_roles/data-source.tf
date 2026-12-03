data "tulpar_roles" "all" {}

output "custom_roles" {
  value = [for r in data.tulpar_roles.all.roles : r.name if !r.builtin]
}
