# Weekly media sets of the library «lib1», kept five weeks, the tapes taken off the site.
resource "tulpar_backup_media_pool" "weekly" {
  name           = "weekly"
  target         = "lib1"
  media_set      = "week"
  retention_days = 35
  offsite        = true
  barcodes       = "W*L8"
}
