resource "ebhelper_asg_warm_pool" "app" {
  asg_name                    = ebhelper_environment_info.app.asg_name
  pool_state                  = "Stopped"
  min_size                    = 1
  max_group_prepared_capacity = 2
  reuse_on_scale_in           = true
}
