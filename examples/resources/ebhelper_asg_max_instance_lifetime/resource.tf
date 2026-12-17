resource "ebhelper_asg_max_instance_lifetime" "app" {
  asg_name                      = ebhelper_environment_info.app.asg_name
  max_instance_lifetime_seconds = 604800 # 7 days
}
