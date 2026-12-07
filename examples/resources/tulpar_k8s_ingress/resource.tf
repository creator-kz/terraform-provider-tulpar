# Two Traefik replicas whatever the number of workers (two never share a worker).
resource "tulpar_k8s_ingress" "site" {
  replicas = "2"
}
