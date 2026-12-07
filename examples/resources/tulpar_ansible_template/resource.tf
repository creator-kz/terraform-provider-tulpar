# The baseline of the shop's web hosts: the playbook site.yml of the project «base» over the inventory «shop».
resource "tulpar_ansible_template" "baseline" {
  name        = "baseline"
  project     = "base"
  playbook    = "site.yml"
  inventory   = "shop"
  limit       = "web"
  tags        = ["baseline"]
  become      = true
  forks       = 10
  credentials = ["deploy", "vault"]
  ask_limit   = true
}
