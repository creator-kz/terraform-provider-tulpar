resource "tulpar_pool" "web" {
  cluster   = "c1"
  name      = "prod/web"
  title     = "Production web"
  priority  = "high"
  alert_pct = 80
  quota = {
    vcpus      = 64
    memory_gib = 256
    disk_gib   = 4096
    guests     = 40
  }
}
