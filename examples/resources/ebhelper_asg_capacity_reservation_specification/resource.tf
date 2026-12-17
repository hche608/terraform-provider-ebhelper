resource "ebhelper_asg_capacity_reservation_specification" "app" {
  asg_name                        = ebhelper_environment_info.app.asg_name
  capacity_reservation_preference = "capacity-reservations-first"
  capacity_reservation_ids        = ["cr-0123456789abcdef0"]
}
