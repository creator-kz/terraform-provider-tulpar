# A server booted over the network from the provisioning network (it waits in «Серверы» as discovered), approved as
# the node evi07 of the cluster c1: the installer answers it, it installs, a person confirms its SSH key from its own
# screen and it joins the cluster.
resource "tulpar_provision_server" "evi07" {
  serial  = "CZ12345678"
  node    = "evi07"
  ip      = "10.10.0.17"
  cluster = "c1"
}

# The same by one of its MACs.
resource "tulpar_provision_server" "evi08" {
  mac     = "b0:7b:25:00:00:08"
  node    = "evi08"
  ip      = "10.10.0.18"
  cluster = "c1"
}
