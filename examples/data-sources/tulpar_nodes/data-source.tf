data "tulpar_nodes" "c1" {
  cluster = "c1"
}

output "online" {
  value = [for n in data.tulpar_nodes.c1.nodes : n.name if n.status == "online"]
}
