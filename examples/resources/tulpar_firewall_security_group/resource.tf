resource "tulpar_firewall_security_group" "admin" {
  cluster = "c1"
  name    = "admin"
  comment = "SSH from the admins' network"
}

resource "tulpar_firewall_rules" "admin" {
  scope   = "group"
  cluster = "c1"
  group   = tulpar_firewall_security_group.admin.name

  rule = [
    { type = "in", action = "ACCEPT", source = "+admins", proto = "tcp", dport = "22" },
  ]
}
