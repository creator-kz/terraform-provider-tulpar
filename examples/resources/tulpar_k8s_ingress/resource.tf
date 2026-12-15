# Two Traefik replicas whatever the number of workers (two never share a worker), the Ingress address held by the
# balancer pair (a Traefik update without refusals).
resource "tulpar_k8s_ingress" "site" {
  replicas = "2"
  address  = "lb"
}
