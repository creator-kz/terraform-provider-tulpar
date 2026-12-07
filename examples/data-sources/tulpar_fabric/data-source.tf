# The fabric of the cluster c1 as its nodes report it: the nodes with a problem, the tunnels that are down.
data "tulpar_fabric" "c1" {
  cluster = "c1"
}

output "fabric_problems" {
  value = { for n in data.tulpar_fabric.c1.nodes : n.name => n.problems if n.severity != null }
}

output "tunnels_down" {
  value = [for t in data.tulpar_fabric.c1.tunnels : "${t.src} → ${t.node}" if !t.up]
}
