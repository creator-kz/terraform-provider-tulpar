# The releases from the company's mirror through its proxy.
resource "tulpar_update_source" "site" {
  url     = "https://mirror.corp.example/tulpar"
  channel = "stable"
  proxy   = "http://proxy.corp.example:3128"
}
