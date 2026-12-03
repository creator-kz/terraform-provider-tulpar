resource "tulpar_sdn_subnet" "web" {
  cluster    = "c1"
  vnet       = tulpar_sdn_vnet.web.vnet
  cidr       = "10.120.0.0/24"
  gateway    = "10.120.0.1"
  dhcp_range = ["10.120.0.100-10.120.0.199"]
}
