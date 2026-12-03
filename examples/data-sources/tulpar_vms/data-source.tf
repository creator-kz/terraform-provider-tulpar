data "tulpar_vms" "templates" {
  cluster  = "c1"
  template = true
}

output "templates" {
  value = { for v in data.tulpar_vms.templates.vms : v.name => v.vmid }
}
