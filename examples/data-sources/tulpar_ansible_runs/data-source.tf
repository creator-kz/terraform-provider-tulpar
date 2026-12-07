# The failed runs of Ansible, newest first.
data "tulpar_ansible_runs" "failed" {
  status = "failed"
}

output "failed_runs" {
  value = [for r in data.tulpar_ansible_runs.failed.runs : "${r.name} (${r.id})"]
}
