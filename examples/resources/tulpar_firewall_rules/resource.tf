resource "tulpar_firewall_rules" "web" {
  scope   = "vm"
  cluster = "c1"
  vmid    = 101

  rule = [
    { type = "in", action = "ACCEPT", proto = "tcp", dport = "443", comment = "HTTPS" },
    { type = "group", group = tulpar_firewall_security_group.admin.name },
  ]
}
