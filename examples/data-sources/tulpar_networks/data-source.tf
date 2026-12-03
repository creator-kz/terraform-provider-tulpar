data "tulpar_networks" "c1" {
  cluster = "c1"
}

output "vnets" {
  value = { for n in data.tulpar_networks.c1.networks : n.vnet => n.subnets }
}
