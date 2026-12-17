# Application Load Balancer Target Group
resource "ebhelper_target_group_attributes" "alb_tg" {
  target_group_arn = ebhelper_environment_info.app.target_group_arns[0]

  attributes = {
    "slow_start.duration_seconds"          = "30"
    "deregistration_delay.timeout_seconds" = "120"
  }
}

# Network Load Balancer Target Group
resource "ebhelper_target_group_attributes" "nlb_tg" {
  target_group_arn = ebhelper_environment_info.app.target_group_arns[0]

  attributes = {
    "deregistration_delay.timeout_seconds"                = "45"
    "deregistration_delay.connection_termination.enabled" = "true"
  }
}
