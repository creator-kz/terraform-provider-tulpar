# On the first of every month two guests are restored from S3 with their network down, started and deleted.
resource "tulpar_backup_restore_test" "monthly" {
  name     = "monthly"
  from     = tulpar_backup_target.s3.name
  guests   = { random = 2 }
  schedule = "*-*-01 05:00"
  storage  = "local-lvm"
  boot     = true
}
