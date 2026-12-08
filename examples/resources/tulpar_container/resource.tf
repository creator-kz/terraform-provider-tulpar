resource "tulpar_container" "dns" {
  cluster    = "c1"
  node       = "evi01"
  name       = "dns1"
  ostemplate = "local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst"
  storage    = "ceph-vm"
  size_gib   = 8
  cores      = 1
  memory     = 512
  ssh_keys   = [file("~/.ssh/id_ed25519.pub")]

  network = {
    bridge = "vmbr0"
    ip     = "10.20.0.53/24"
    gw     = "10.20.0.1"
  }

  # eth1 on the storage network; a mount point for the zones' files (1.0.0)
  more_networks = [{ bridge = "vmbr0", vlan = 30, ip = "10.30.0.53/24" }]
  mounts        = [{ path = "/var/lib/bind", storage = "ceph-vm", size_gib = 2 }]
}
