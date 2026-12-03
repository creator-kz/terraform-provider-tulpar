resource "tulpar_drs_settings" "c1" {
  cluster    = "c1"
  enabled    = true
  automation = "partial"
  threshold  = 3
  concurrency = {
    cluster = 2
    node    = 1
  }
}
