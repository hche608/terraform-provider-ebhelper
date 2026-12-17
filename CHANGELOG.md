# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-18

### Added

- `ebhelper_environment_info`: expose `listener_arns` attribute discovered via `DescribeListeners`
- `ebhelper_asg_metrics_collection`: manage CloudWatch metrics collection on EB-managed ASGs
- `ebhelper_asg_suspended_processes`: suspend/resume specific scaling processes on EB-managed ASGs
- `ebhelper_asg_warm_pool`: manage warm pool configuration on EB-managed ASGs
- `ebhelper_asg_instance_protection`: manage `NewInstancesProtectedFromScaleIn` on EB-managed ASGs
- `ebhelper_asg_availability_zone_distribution`: manage AZ capacity distribution strategy on EB-managed ASGs
- `ebhelper_asg_capacity_reservation_specification`: manage EC2 Capacity Reservation preferences and targets on EB-managed ASGs
- `ebhelper_lb_attributes`: manage generic ELBv2 Load Balancer (ALB/NLB/GWLB) attributes, including NLB `load_balancing.cross_zone.enabled`, sharing underlying implementation with `ebhelper_alb_attributes`
- `ebhelper_target_group_attributes`: manage target group attributes on EB-managed ALB/NLB target groups (including NLB `load_balancing.cross_zone.enabled` examples and acceptance coverage)
- `ebhelper_listener_attributes`: manage ALPN policy and mutual authentication (mTLS) on EB-managed ELBv2 listeners
- `ImportState` support across all resources
- Real AWS acceptance test suite (`TF_ACC=1`) with `Snapshot + Match` framework
- Automated Terraform Registry documentation generation and validation via `tfplugindocs` (`go generate ./...`, `examples/`, `templates/`, and CI drift check)

### Fixed

- Resource audit fixes, unit tests, and documentation updates
- CI and GoReleaser v2 release workflow fixes

## [0.1.0] - 2026-06-30

### Added

- `ebhelper_environment_info` resource — discovers EB environment infrastructure (ASG, LB, target groups) during apply with configurable polling/retry
- `ebhelper_asg_health_check` resource — manages health check type (EC2/ELB) and grace period on EB-managed ASGs with drift detection
- `ebhelper_asg_instance_maintenance_policy` resource — manages instance maintenance policy (min/max healthy percentage) on EB-managed ASGs with drift detection
- `ebhelper_asg_termination_policy` resource — manages termination policies on EB-managed ASGs
- `ebhelper_asg_default_cooldown` resource — manages default cooldown period on EB-managed ASGs
- `ebhelper_asg_max_instance_lifetime` resource — manages maximum instance lifetime on EB-managed ASGs
- `ebhelper_asg_default_instance_warmup` resource — manages default instance warmup period on EB-managed ASGs
- `ebhelper_alb_attributes` resource — manages selected ALB attributes on EB-created Application Load Balancers
- Provider configuration with optional `region` and `assume_role` block for cross-account access
- Handles multiple ASGs from immutable deployments (selects active ASG via EB API)
- De-duplicates load balancer ARNs when multiple target groups point to the same ALB
- Full Terraform lifecycle: Create, Read (drift detection), Update, Delete (reset to defaults)
- Unit tests with testify/mock and terraform-plugin-testing framework
- CI pipeline via GitHub Actions
- Apache 2.0 license
