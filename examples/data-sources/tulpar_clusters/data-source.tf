data "tulpar_clusters" "all" {}

output "quorate" {
  value = { for c in data.tulpar_clusters.all.clusters : c.id => c.quorate }
}
