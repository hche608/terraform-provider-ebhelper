resource "ebhelper_asg_suspended_processes" "app" {
  asg_name  = ebhelper_environment_info.app.asg_name
  processes = ["AlarmNotification", "ScheduledActions"]
}
