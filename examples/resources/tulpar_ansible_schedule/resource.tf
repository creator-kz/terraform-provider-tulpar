# The baseline every night at 02:00 (the controller's time zone).
resource "tulpar_ansible_schedule" "nightly" {
  name     = "nightly"
  template = "baseline"
  cron     = "0 2 * * *"
}
