# A PostgreSQL cluster of three VMs (Patroni) with a VIP for the replicas, and Keycloak on it.
resource "tulpar_service" "db" {
  name    = "db"
  kind    = "postgresql"
  mode    = "ha"
  members = 3
  size = {
    cores     = 4
    memory_mb = 16384
    disk_gb   = 200
  }
  options = {
    sync            = true
    readonly_vip    = true
    max_connections = 500
  }
}

resource "tulpar_service" "sso" {
  name = "sso"
  kind = "keycloak"
  options = {
    database = tulpar_service.db.name
    hostname = "sso.corp.example.kz"
  }
}

output "db_endpoint" {
  value = tulpar_service.db.endpoint
}
