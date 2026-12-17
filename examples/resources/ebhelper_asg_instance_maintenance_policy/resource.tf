resource "ebhelper_asg_instance_maintenance_policy" "app" {
  asg_name               = ebhelper_environment_info.app.asg_name
  min_healthy_percentage = 90
  max_healthy_percentage = 120
}
