# One node in the test environment, whatever its groups say.
resource "tulpar_puppet_node" "db01" {
  instance    = "puppet"
  certname    = "db01.corp.example.kz"
  environment = "test"
}
