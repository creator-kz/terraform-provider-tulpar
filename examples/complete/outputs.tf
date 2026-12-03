output "web" {
  description = "The web VMs: their numbers and where they run now."
  value       = { for vm in tulpar_vm.web : vm.name => { vmid = vm.vmid, node = vm.current_node } }
}

output "cache" {
  description = "The cache's address."
  value       = tulpar_container.cache.network.ip
}
