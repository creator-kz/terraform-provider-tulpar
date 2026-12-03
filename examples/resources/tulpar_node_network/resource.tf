# A bridge for the VMs' traffic on the second port, aware of VLANs.
resource "tulpar_node_network" "vms" {
  node              = "evi01"
  iface             = "vmbr1"
  type              = "bridge"
  bridge_ports      = ["eno2"]
  bridge_vlan_aware = true
  comments          = "VM traffic"
}

# The storage network: a VLAN on it with an address of the node.
resource "tulpar_node_network" "storage" {
  node  = "evi01"
  iface = "${tulpar_node_network.vms.iface}.30"
  type  = "vlan"
  cidr  = "10.30.0.11/24"
  mtu   = 9000
}
