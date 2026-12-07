# The servers waiting for approval: what a tulpar_provision_server can approve.
data "tulpar_provision_servers" "waiting" {
  state = "discovered"
}

output "waiting" {
  value = { for s in data.tulpar_provision_servers.waiting.servers : s.serial => s.macs }
}
