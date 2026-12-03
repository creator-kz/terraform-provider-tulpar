resource "tulpar_role" "ops" {
  name       = "Ops"
  title      = "Operators of the web pools"
  privileges = ["vm.power", "vm.console", "vm.snapshot"]
}
