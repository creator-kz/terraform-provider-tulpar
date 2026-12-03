resource "tulpar_sdn_vnet" "web" {
  cluster = "c1"
  vnet    = "web"
  zone    = tulpar_sdn_zone.prod.zone
  tag     = 120
  alias   = "Web servers"
}
