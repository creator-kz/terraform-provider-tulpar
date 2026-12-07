# The «performance» profile, larger NIC rings on every node, swap left as it is.
resource "tulpar_node_tuning" "site" {
  profile = "performance"
  enable  = ["TUN-NIC-RING"]
  disable = ["TUN-SWAP"]
}
