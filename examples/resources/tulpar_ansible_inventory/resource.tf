# The shop's hosts in two groups, and the site's own VMs tagged «shop» added at each run.
resource "tulpar_ansible_inventory" "shop" {
  name        = "shop"
  description = "the shop's web and database hosts"
  vars        = "ntp_server: 10.0.0.1"
  groups = [
    { name = "web", vars = "http_port: 8080" },
    { name = "db" },
  ]
  hosts = [
    { name = "web01", address = "10.1.0.11", groups = ["web"] },
    { name = "web02", address = "10.1.0.12", groups = ["web"] },
    { name = "db01", address = "10.1.0.21", groups = ["db"], vars = "pg_role: primary" },
  ]
  cluster_vms = true
  vm_tags     = ["shop"]
}
