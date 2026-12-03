data "tulpar_containers" "c1" {
  cluster = "c1"
}

output "containers" {
  value = [for c in data.tulpar_containers.c1.containers : c.name]
}
