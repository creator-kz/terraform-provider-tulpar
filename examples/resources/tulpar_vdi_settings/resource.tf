# VDI on: users sign in from the corp directory, the RDP gateway takes them to the stations.
resource "tulpar_vdi_settings" "site" {
  enabled = true
  portal = {
    providers     = ["corp", "local"]
    session_hours = 8
  }
  rdp_gateway = {
    enabled = true
    address = "vdi.example.org"
  }
}
