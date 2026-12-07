# The notifications by mail: the keys named here are managed, the others stay as the console has them; a key taken
# out goes back to its default. The SMTP password is written and never read back (Terraform 1.11+).
variable "smtp_password" {
  type      = string
  sensitive = true
}

resource "tulpar_settings" "notify" {
  section = "notify"
  values = {
    email         = ["duty@corp.example"]
    min_severity  = "warning"
    repeat_hours  = 12
    smtp_host     = "smtp.corp.example"
    smtp_port     = 587
    smtp_security = "starttls"
    smtp_user     = "ozek"
    from_address  = "ozek@corp.example"
  }
  secrets_wo         = { smtp_password = var.smtp_password }
  secrets_wo_version = 1
}

# The thresholds of the monitor.
resource "tulpar_settings" "thresholds" {
  section = "thresholds"
  values = {
    storage_warn_pct = 80
    storage_crit_pct = 90
  }
}
