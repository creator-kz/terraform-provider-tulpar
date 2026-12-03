resource "tulpar_app" "backup" {
  name    = "backup"
  title   = "Backup system"
  expires = "2027-12-31"
  allow   = ["10.20.0.0/24"]
}

# The application's secret is in the state (sensitive): keep the state encrypted.
output "backup_secret" {
  value     = tulpar_app.backup.secret
  sensitive = true
}
