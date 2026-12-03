# Copy runs that failed (the latest the API keeps).
data "tulpar_backup_runs" "failed" {
  kind  = "copy"
  state = "failed"
}

output "failed_copies" {
  value = [for r in data.tulpar_backup_runs.failed.runs : "${r.policy}: ${r.error}"]
}
