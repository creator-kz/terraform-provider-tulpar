# A project kept in the console: the files named here are the resource's, the others are left.
resource "tulpar_ansible_project" "base" {
  name = "base"
  files = {
    "site.yml"                 = file("${path.module}/ansible/site.yml")
    "roles/web/tasks/main.yml" = file("${path.module}/ansible/roles/web/tasks/main.yml")
  }
}

# A project taken from Git at each run, with a Git credential.
resource "tulpar_ansible_credential" "gitlab" {
  name              = "gitlab"
  kind              = "git"
  user              = "ci"
  secret_wo         = var.gitlab_token
  secret_wo_version = 1
}

variable "gitlab_token" {
  type      = string
  sensitive = true
}

resource "tulpar_ansible_project" "ops" {
  name       = "ops"
  source     = "git"
  url        = "https://git.corp.example.kz/ops/ansible.git"
  branch     = "main"
  credential = tulpar_ansible_credential.gitlab.name
}
