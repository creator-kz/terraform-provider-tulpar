# The office pool's desktops that need an operator.
data "tulpar_vdi_desktops" "office" {
  pool = "office"
}

output "broken_desktops" {
  value = [for d in data.tulpar_vdi_desktops.office.desktops : "${d.name}: ${d.error}" if d.state == "error"]
}
