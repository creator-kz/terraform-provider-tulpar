# Agents of the corporate domain get their certificates signed by the site's password.
resource "tulpar_puppet_autosign" "puppet" {
  instance = "puppet"
  mode     = "secret"
  patterns = ["*.corp.example.kz"]
}
