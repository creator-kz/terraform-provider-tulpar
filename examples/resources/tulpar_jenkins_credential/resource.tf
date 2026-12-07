# A Git account for the pipelines, its password written and never read back (Terraform 1.11+). Jenkins keeps no
# secret a change could leave out: a change of the credential makes it anew with its secret.
variable "gitlab_password" {
  type      = string
  sensitive = true
}

resource "tulpar_jenkins_credential" "gitlab" {
  instance          = "ci"
  name              = "gitlab"
  kind              = "userpass"
  user              = "ci"
  description       = "GitLab"
  secret_wo         = var.gitlab_password
  secret_wo_version = 1
}
