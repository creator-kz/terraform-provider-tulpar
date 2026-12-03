data "tulpar_privileges" "all" {}

output "vm_privileges" {
  value = [for p in data.tulpar_privileges.all.privileges : p.id if startswith(p.id, "vm.")]
}
