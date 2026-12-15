# Argo CD on; its administrators: the site's argocd-admins and the platform team (AD groups).
resource "tulpar_k8s_delivery" "site" {
  enabled      = true
  admin_groups = ["argocd-admins", "Platform team"]
}
