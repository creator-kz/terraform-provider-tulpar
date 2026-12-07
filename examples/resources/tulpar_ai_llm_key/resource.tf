# The assistant's language model: its address and name are settings, its key is written and never read back.
variable "llm_key" {
  type      = string
  sensitive = true
}

resource "tulpar_settings" "ai" {
  section = "ai"
  values = {
    llm_enabled = true
    llm_url     = "https://llm.corp.example/v1"
    llm_model   = "qwen3-32b"
  }
}

resource "tulpar_ai_llm_key" "site" {
  api_key_wo         = var.llm_key
  api_key_wo_version = 1
}
