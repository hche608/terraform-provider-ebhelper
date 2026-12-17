# ALB Mutual Authentication (mTLS)
resource "ebhelper_listener_attributes" "alb_mtls" {
  listener_arn = ebhelper_environment_info.app.listener_arns[0]

  mutual_authentication = {
    mode                             = "verify"
    trust_store_arn                  = aws_lb_trust_store.clients.arn
    advertise_trust_store_ca_names   = "on"
    ignore_client_certificate_expiry = false
  }
}

# NLB TLS ALPN Policy
resource "ebhelper_listener_attributes" "nlb_alpn" {
  listener_arn = ebhelper_environment_info.app.listener_arns[0]
  alpn_policy  = "HTTP2Preferred"
}
