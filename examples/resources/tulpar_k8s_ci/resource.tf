# Two runner pods taking jobs tagged docker or linux (and untagged ones), a job up to 4 CPUs and 8 GiB; the image
# builds on; the pipelines' registry: Harbor when it is deployed, GitLab's otherwise.
resource "tulpar_k8s_ci" "site" {
  runners         = 2
  concurrent      = 4
  cpu_limit_m     = 4000
  memory_limit_mb = 8192
  tags            = ["docker", "linux"]
  image_builds    = true
  registry        = "auto"
}
