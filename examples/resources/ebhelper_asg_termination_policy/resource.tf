resource "ebhelper_asg_termination_policy" "app" {
  asg_name             = ebhelper_environment_info.app.asg_name
  termination_policies = ["OldestInstance"]
}
