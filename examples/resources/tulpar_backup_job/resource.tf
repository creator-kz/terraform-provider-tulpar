# Every night at 21:00: the guests 101 and 102 of cluster c1 to the backup storage «backup-nfs», the last 7 backups
# and one a week for a month kept.
resource "tulpar_backup_job" "nightly" {
  cluster     = "c1"
  schedule    = "21:00"
  storage     = "backup-nfs"
  mode        = "snapshot"
  vmids       = [101, 102]
  keep_last   = 7
  keep_weekly = 4
  comment     = "nightly, by Terraform"
}

# Every guest of c1 but the test ones, on Sundays, to a PBS (PBS keeps its own retention: no keep_*).
resource "tulpar_backup_job" "weekly" {
  cluster  = "c1"
  job_id   = "backup-weekly-pbs"
  schedule = "sun 01:00"
  storage  = "pbs1"
  exclude  = [900, 901]
}
