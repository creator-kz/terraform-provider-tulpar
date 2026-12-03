data "tulpar_vm" "template" {
  cluster = "c1"
  name    = "tpl-debian-13"
}

resource "tulpar_vm" "from_template" {
  cluster = "c1"
  name    = "app2"
  source = {
    clone = { vmid = data.tulpar_vm.template.vmid }
  }
}
