resource "tulpar_ipam_segment" "shop" {
  segment = "shop"
  pool    = tulpar_ipam_pool.tenants.name
  tenant  = "shop"
  owner   = "shop-team"
}

output "shop_network" {
  value = "${tulpar_ipam_segment.shop.cidr} via ${tulpar_ipam_segment.shop.gateway}"
}
