resource "tulpar_firewall_options" "web" {
  scope      = "vm"
  cluster    = "c1"
  vmid       = 101
  enable     = true
  policy_in  = "DROP"
  policy_out = "ACCEPT"
  ipfilter   = true
}
