# The training room's PCs: any free one for a user, woken over the network when they are off.
resource "tulpar_vdi_station_group" "hall" {
  name  = "hall"
  title = "Training room"
  hosts = [
    { name = "pc1", address = "10.20.30.41", mac = "00:11:22:33:44:01" },
    { name = "pc2", address = "10.20.30.42", mac = "00:11:22:33:44:02" },
    { name = "pc3", address = "10.20.30.43", port = 3390, enabled = false },
  ]
  wake = { broadcast = "10.20.30.255" }
}
