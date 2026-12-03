# The kiosks: thin clients of the policy «kiosk».
data "tulpar_vdi_devices" "kiosks" {
  policy = "kiosk"
}

output "kiosks" {
  value = { for d in data.tulpar_vdi_devices.kiosks.devices : d.name => d.ip }
}
