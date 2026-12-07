# An SSH key pair the console makes: put its public key on the hosts.
resource "tulpar_ansible_credential" "deploy" {
  name         = "deploy"
  kind         = "ssh"
  user         = "deploy"
  generate_key = true
}

# The Vault password of the playbooks, written and never read back (Terraform 1.11+).
variable "vault_password" {
  type      = string
  sensitive = true
}

resource "tulpar_ansible_credential" "vault" {
  name              = "vault"
  kind              = "vault"
  secret_wo         = var.vault_password
  secret_wo_version = 1
}

output "deploy_public_key" {
  value = tulpar_ansible_credential.deploy.public_key
}
