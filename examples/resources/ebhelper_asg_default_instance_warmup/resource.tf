resource "ebhelper_asg_default_instance_warmup" "app" {
  asg_name       = ebhelper_environment_info.app.asg_name
  warmup_seconds = 120
}
