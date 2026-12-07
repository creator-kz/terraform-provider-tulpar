# The PostgreSQL instances and their addresses.
data "tulpar_services" "pg" {
  kind = "postgresql"
}

output "pg_endpoints" {
  value = { for i in data.tulpar_services.pg.instances : i.name => i.endpoint }
}
