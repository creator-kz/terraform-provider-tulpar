# The site's licence key as the vendor sent it; a new text — a new version (the old key removed).
resource "tulpar_licence_key" "site" {
  text_wo         = file("${path.module}/licence-2027.txt")
  text_wo_version = 1
}

output "licence_until" {
  value = tulpar_licence_key.site.not_after
}
