# An environment kept in the console, deployed at each change (the apply waits for the deployment).
resource "tulpar_puppet_environment" "test" {
  instance = "puppet"
  name     = "test"
  deploy   = true
  files = {
    "manifests/site.pp" = file("${path.module}/puppet/site.pp")
    "data/common.yaml"  = file("${path.module}/puppet/common.yaml")
  }
}

# An environment taken from Git with an Ansible credential of the kind git.
resource "tulpar_puppet_environment" "staging" {
  instance   = "puppet"
  name       = "staging"
  source     = "git"
  url        = "https://git.corp.example.kz/ops/puppet.git"
  ref        = "staging"
  credential = tulpar_ansible_credential.gitlab.name
}
