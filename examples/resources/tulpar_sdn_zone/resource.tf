resource "tulpar_sdn_zone" "prod" {
  cluster = "c1"
  zone    = "prod"
  type    = "vlan"
  bridge  = "vmbr1"
}
