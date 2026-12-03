data "tulpar_licence" "site" {}

check "licence" {
  assert {
    condition     = data.tulpar_licence.site.days_left > 30
    error_message = "The site licence ends in ${data.tulpar_licence.site.days_left} days."
  }
}
