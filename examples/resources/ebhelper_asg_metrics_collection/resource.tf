resource "ebhelper_asg_metrics_collection" "app" {
  asg_name    = ebhelper_environment_info.app.asg_name
  granularity = "1Minute"
  metrics     = ["GroupMinSize", "GroupMaxSize", "GroupTotalInstances"]
}
