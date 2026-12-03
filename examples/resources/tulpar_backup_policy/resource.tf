# Every night the newest backup of each production guest goes to S3; seven daily and four weekly copies stay there.
resource "tulpar_backup_policy" "to_s3" {
  name     = "to-s3"
  from     = ["bk-nas"]
  to       = tulpar_backup_target.s3.name
  guests   = { tags = ["prod"], exclude = ["scratch"] }
  select   = "latest"
  schedule = "daily"
  keep     = { daily = 7, weekly = 4 }
}

# Weekly to tape through a media pool.
resource "tulpar_backup_policy" "to_tape" {
  name     = "weekly-tape"
  from     = ["bk-nas"]
  to       = tulpar_backup_media_pool.weekly.name
  guests   = { all = true }
  schedule = "sun 03:00"
}
