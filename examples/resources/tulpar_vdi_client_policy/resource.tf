# Kiosks of the hall: straight to the office pool over SPICE, signed out after ten idle minutes.
resource "tulpar_vdi_client_policy" "kiosk" {
  name            = "kiosk"
  title           = "Kiosk"
  protocols       = ["spice"]
  autoconnect     = "pool:${tulpar_vdi_pool.office.name}"
  usb             = true
  idle_logout_min = 10
  on_disconnect   = "logout"
  keyboard        = "us,ru,kk"
}
