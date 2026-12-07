# Every node gets the base profile; the web servers — nginx on their port. A later group overrides an earlier one:
# depends_on keeps the order the groups are made in.
resource "tulpar_puppet_group" "base" {
  instance = "puppet"
  name     = "base"
  patterns = ["*"]
  classes  = <<-YAML
    - profile::base
    - profile::ntp
  YAML
}

resource "tulpar_puppet_group" "web" {
  instance    = "puppet"
  name        = "web"
  patterns    = ["web*"]
  environment = "production"
  classes     = <<-YAML
    profile::nginx:
      port: 8080
  YAML
  parameters  = "role: web\n"
  depends_on  = [tulpar_puppet_group.base]
}
