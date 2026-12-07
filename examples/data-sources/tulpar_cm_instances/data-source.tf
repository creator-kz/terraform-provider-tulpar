# What configuration management runs on: the `instance` of the Jenkins and Puppet resources.
data "tulpar_cm_instances" "all" {}

output "jenkins" {
  value = [for j in data.tulpar_cm_instances.all.jenkins : j.name]
}

output "puppet_servers" {
  value = { for p in data.tulpar_cm_instances.all.puppet : p.name => p.fqdn }
}
