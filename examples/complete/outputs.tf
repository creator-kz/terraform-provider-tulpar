output "web" {
  description = "The web VMs: their numbers and where they run now."
  value       = { for vm in tulpar_vm.web : vm.name => { vmid = vm.vmid, node = vm.current_node } }
}

output "cache" {
  description = "The cache's address."
  value       = tulpar_container.cache.network.ip
}

output "backup_policy" {
  description = "The policy copying the shop's backups (none unless var.backup)."
  value       = var.backup ? tulpar_backup_policy.shop[0].id : null
}

output "vdi_pool" {
  description = "The staff's pool of desktops (none unless var.vdi)."
  value       = var.vdi ? tulpar_vdi_pool.shop[0].id : null
}

output "cm_public_key" {
  description = "With var.cm: the public key to put on the shop's VMs for Ansible (none unless var.cm)."
  value       = var.cm ? tulpar_ansible_credential.shop[0].public_key : null
}
