resource "ebhelper_asg_instance_protection" "app" {
  asg_name              = ebhelper_environment_info.app.asg_name
  protect_from_scale_in = true
}
