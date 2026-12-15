# The shop team's applications: each directory deploy/<namespace> of its two repositories is an application in that
# namespace, delivered by itself on each commit — but not on Friday nights and weekends, unless a person syncs it.
resource "tulpar_k8s_delivery_project" "shop" {
  name         = "shop"
  repositories = ["team/shop", "team/shop-api"]
  namespaces   = ["shop", "shop-api"]
  sync         = "auto"
  prune        = true
  windows = [
    { kind = "deny", schedule = "0 22 * * 5", duration = "58h", manual_sync = true },
  ]
  groups     = ["Shop devs"]
  depends_on = [tulpar_k8s_delivery.site]
}
