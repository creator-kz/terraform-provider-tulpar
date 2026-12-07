# SMS through a provider's HTTP API: its key is written and never read back (Terraform 1.11+) and never follows its
# address to another host unless written again.
variable "sms_key" {
  type      = string
  sensitive = true
}

resource "tulpar_gsm" "site" {
  enabled = true
  backend = "provider"
  sms_provider = {
    url       = "https://sms.example.net/api/send"
    method    = "POST"
    json_body = jsonencode({ to = "{number}", text = "{text}", key = "{key}" })
    headers   = { "Content-Type" = "application/json" }
    ok_match  = "\"status\":\"ok\""
  }
  notify_numbers          = ["+77011234567"]
  min_severity            = "critical"
  provider_key_wo         = var.sms_key
  provider_key_wo_version = 1
}
