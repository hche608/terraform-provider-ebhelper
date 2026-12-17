# Network Load Balancer (NLB): enable cross-zone load balancing & client routing policy
resource "ebhelper_lb_attributes" "nlb" {
  load_balancer_arn = ebhelper_environment_info.app.load_balancer_arns[0]

  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
    "dns_record.client_routing_policy"  = "any_availability_zone"
  }
}

# Application Load Balancer (ALB): HTTP routing & TLS attributes
resource "ebhelper_lb_attributes" "alb" {
  load_balancer_arn = ebhelper_environment_info.app.load_balancer_arns[0]

  attributes = {
    "idle_timeout.timeout_seconds"                             = "120"
    "routing.http.xff_client_port.enabled"                     = "true"
    "routing.http.x_amzn_tls_version_and_cipher_suite.enabled" = "true"
  }
}
