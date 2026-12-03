# Office desktops: linked clones of the golden template, handed to any free user and made anew after they leave.
data "tulpar_vm" "win11_gold" {
  cluster = "c1"
  name    = "win11-gold"
}

resource "tulpar_vdi_pool" "office" {
  name      = "office"
  title     = "Office"
  cluster   = "c1"
  type      = "automated"
  template  = data.tulpar_vm.win11_gold.vmid
  protocols = ["spice", "html5"]
  max       = 50
  min       = 5
  spare     = 3
}

# Engineers' own workstations: existing VMs, each kept by its user.
resource "tulpar_vdi_pool" "cad" {
  name       = "cad"
  cluster    = "c1"
  type       = "manual"
  vms        = [310, 311, 312]
  assignment = "dedicated"
  protocols  = ["rdp"]
}
