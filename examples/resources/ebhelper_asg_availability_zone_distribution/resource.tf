resource "ebhelper_asg_availability_zone_distribution" "app" {
  asg_name                       = ebhelper_environment_info.app.asg_name
  capacity_distribution_strategy = "balanced-only"
}
