# The AI on duty: its skills on, the cleanup of a full root partition off; the morning digest at 07:30 to Telegram
# and by mail. Skills and procedures not named keep the site's settings.
resource "tulpar_ai_duty_settings" "duty" {
  skills_enabled = true
  skills = {
    "rootfs-cleanup" = false
  }
  procedures = {
    "digest" = {
      enabled  = true
      schedule = "daily 07:30"
      telegram = true
      mail     = true
    }
  }
}
