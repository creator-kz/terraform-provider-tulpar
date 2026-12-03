data "tulpar_sites" "all" {}

output "sites" {
  value = [for s in data.tulpar_sites.all.sites : s.id]
}
