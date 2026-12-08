# A guest by its number, whatever its kind — a VM or a container.
data "tulpar_guest" "g" {
  cluster = "c1"
  vmid    = 103
}

output "guest" {
  value = "${data.tulpar_guest.g.kind} ${data.tulpar_guest.g.name} on ${data.tulpar_guest.g.node} (${data.tulpar_guest.g.status})"
}
