# The rules enabled explicitly, and those not yet applied by every node.
data "tulpar_tuning_rules" "enabled" {
  choice = "enable"
}

data "tulpar_tuning_rules" "all" {}

output "pending" {
  value = [for r in data.tulpar_tuning_rules.all.rules : r.id if r.pending > 0]
}
