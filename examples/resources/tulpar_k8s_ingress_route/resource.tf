# grafana.corp.example.kz → the service grafana of the namespace monitoring, through both middlewares in their order.
resource "tulpar_k8s_ingress_route" "grafana" {
  name = "grafana"
  host = "grafana.corp.example.kz"
  service = {
    namespace = "monitoring"
    name      = "grafana"
    port      = 3000
  }
  middlewares = [
    tulpar_k8s_ingress_middleware.office.name,
    tulpar_k8s_ingress_middleware.grafana_auth.name,
  ]
}
