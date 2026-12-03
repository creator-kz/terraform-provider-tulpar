# An ISO image downloaded by the node from a mirror (the node checks its SHA-256).
resource "tulpar_storage_file" "debian" {
  cluster  = "c1"
  node     = "evi01"
  storage  = "local"
  content  = "iso"
  url      = "https://mirror.corp.example/debian/debian-13.1.0-amd64-netinst.iso"
  checksum = "0000000000000000000000000000000000000000000000000000000000000000"
}

# A cloud image uploaded from the machine running Terraform.
resource "tulpar_storage_file" "noble" {
  cluster     = "c1"
  node        = "evi01"
  storage     = "local"
  content     = "import"
  source_file = "images/noble-server-cloudimg-amd64.qcow2"
}
