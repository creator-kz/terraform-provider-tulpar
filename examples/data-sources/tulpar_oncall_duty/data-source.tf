data "tulpar_oncall_duty" "now" {}

output "on_duty" {
  value = data.tulpar_oncall_duty.now.primary
}

check "duty" {
  assert {
    condition     = data.tulpar_oncall_duty.now.primary != null
    error_message = "Nobody is on duty now."
  }
}
