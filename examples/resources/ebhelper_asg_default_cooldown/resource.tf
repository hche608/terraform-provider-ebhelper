resource "ebhelper_asg_default_cooldown" "app" {
  asg_name         = ebhelper_environment_info.app.asg_name
  cooldown_seconds = 180
}
