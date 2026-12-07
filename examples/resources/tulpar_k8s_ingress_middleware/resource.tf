# Only the office's networks, then a login: the users are written only (Terraform 1.11+ or OpenTofu 1.11+).
resource "tulpar_k8s_ingress_middleware" "office" {
  name    = "office"
  type    = "ip_allow"
  sources = ["10.10.0.0/16", "192.0.2.0/24"]
}

variable "grafana_users" {
  type      = string
  sensitive = true
  ephemeral = true # a line «login:password» each
}

resource "tulpar_k8s_ingress_middleware" "grafana_auth" {
  name             = "grafana-auth"
  type             = "basic_auth"
  users_wo         = var.grafana_users
  users_wo_version = 1 # change it to send the users again
}
