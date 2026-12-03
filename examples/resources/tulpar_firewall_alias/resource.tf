resource "tulpar_firewall_alias" "dns" {
  cluster = "c1"
  name    = "dns"
  cidr    = "10.20.0.53"
  comment = "The resolver"
}
