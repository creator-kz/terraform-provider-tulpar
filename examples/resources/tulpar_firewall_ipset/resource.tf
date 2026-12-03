resource "tulpar_firewall_ipset" "admins" {
  scope   = "cluster"
  cluster = "c1"
  name    = "admins"
  comment = "The admins' networks"

  entry = [
    { cidr = "10.20.1.0/24" },
    { cidr = "10.20.1.13", nomatch = true, comment = "a kiosk" },
  ]
}
