# Excel of the farm «rds», published as a RemoteApp.
resource "tulpar_vdi_app" "excel" {
  name    = "excel"
  title   = "Excel"
  farm    = tulpar_vdi_farm.rds.name
  program = "||excel"
}
