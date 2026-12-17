provider "ebhelper" {
  region = "ap-southeast-2"
}

resource "ebhelper_environment_info" "app" {
  application_name = "my-app"
  environment_name = "my-app-production"
}

resource "ebhelper_asg_health_check" "app" {
  asg_name          = ebhelper_environment_info.app.asg_name
  health_check_type = "ELB"
}

resource "aws_autoscaling_schedule" "scale_up" {
  autoscaling_group_name = ebhelper_environment_info.app.asg_name
  scheduled_action_name  = "scale-up"
  recurrence             = "0 7 * * MON-FRI"
  desired_capacity       = 2
  min_size               = 2
  max_size               = 4
  time_zone              = "Pacific/Auckland"
}
