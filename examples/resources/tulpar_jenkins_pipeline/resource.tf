# A pipeline whose Jenkinsfile is kept here, with its parameters in the order the build form shows them.
resource "tulpar_jenkins_pipeline" "app" {
  instance = "ci"
  name     = "app-build"
  script   = file("${path.module}/Jenkinsfile")
  keep     = 20
  params = [
    { name = "ENV", type = "choice", choices = ["test", "prod"], description = "Where to deploy" },
    { name = "DRY_RUN", type = "boolean", default = "true" },
  ]
}

# A pipeline that takes its Jenkinsfile from Git, polled every 15 minutes, with a Jenkins credential.
resource "tulpar_jenkins_pipeline" "ops" {
  instance    = "ci"
  name        = "ops-deploy"
  source      = "git"
  url         = "https://git.corp.example.kz/ops/deploy.git"
  branch      = "*/main"
  credential  = tulpar_jenkins_credential.gitlab.name
  script_path = "ci/Jenkinsfile"
  poll        = "H/15 * * * *"
}
