resource "tulpar_ha" "web" {
  cluster     = "c1"
  vmid        = tulpar_vm.web.vmid
  state       = "started"
  max_restart = 2
}

resource "tulpar_ha" "dns" {
  kind    = "container"
  cluster = "c1"
  vmid    = tulpar_container.dns.vmid
}
