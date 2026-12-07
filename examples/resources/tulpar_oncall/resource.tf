# The duty of the operations team: two people in a weekly rotation; the escalation wakes the one on duty in
# Telegram, calls through the PBX after five minutes, then wakes everyone. The overrides (vacations) are left to the
# console: an apply keeps them.
variable "pbx_password" {
  type      = string
  sensitive = true
}

resource "tulpar_oncall" "ops" {
  enabled = true
  people = [
    { user = "ivanov@corp", phone = "+77011234567" },
    { user = "petrov@corp", phone = "+77017654321", sms = false },
  ]
  rotations = [
    { name = "ops", members = ["ivanov@corp", "petrov@corp"], weekday = 1, handover = "09:00" },
  ]
  policy = {
    levels = [
      { after_min = 0, who = "primary", via = ["telegram"] },
      { after_min = 5, who = "primary", via = ["call"] },
      { after_min = 20, who = "everyone", via = ["telegram", "call"] },
    ]
  }
  sip = {
    enabled = true
    pbx     = "pbx.corp.example"
    user    = "ozek"
  }
  sip_password_wo         = var.pbx_password
  sip_password_wo_version = 1
}
