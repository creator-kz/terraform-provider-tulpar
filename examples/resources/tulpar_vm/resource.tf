# A VM from a cloud image, set up by cloud-init.
resource "tulpar_vm" "web" {
  cluster = "c1"
  node    = "evi01"
  name    = "web1"
  cores   = 2
  memory  = 4096
  pool    = "prod/web"
  tags    = ["web"]

  source = {
    image = {
      volid   = "local:import/noble-server-cloudimg-amd64.qcow2"
      storage = "ceph-vm"
    }
  }
  disk = [
    { interface = "scsi0", size_gib = 32 },
    { interface = "scsi1", size_gib = 100, storage = "ceph-vm" },
  ]
  network = [
    { bridge = "vmbr0", firewall = true },
  ]
  cloud_init = {
    user     = "ops"
    ssh_keys = [file("~/.ssh/id_ed25519.pub")]
    ip       = [{ address = "10.20.0.31/24", gateway = "10.20.0.1" }]
  }
}

# A VM cloned from a template.
resource "tulpar_vm" "app" {
  cluster = "c1"
  name    = "app1"
  source = {
    clone = {
      vmid = 9000
      full = true
    }
  }
}
