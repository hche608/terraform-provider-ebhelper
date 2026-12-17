resource "ebhelper_asg_health_check" "app" {
  asg_name                  = ebhelper_environment_info.app.asg_name
  health_check_type         = "ELB"
  health_check_grace_period = 300
}
