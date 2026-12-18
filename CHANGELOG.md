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

- `awsclient`: wire `assume_role.session_name` into `stscreds.AssumeRoleOptions.RoleSessionName` and ignore missing ASGs in `asg_*` `Delete()` methods
- `ebhelper_asg_default_instance_warmup`: map AWS `nil` `DefaultInstanceWarmup` to `-1` in `Read()` to prevent drift
- `ebhelper_asg_warm_pool`: preserve `-1` for `max_group_prepared_capacity` when AWS returns `nil`, add `deleteWaitTimeout`, and ignore missing ASGs in `Delete()` / polling
- `ebhelper_asg_metrics_collection`: remove state instead of writing an empty set when all-metrics mode finds 0 enabled metrics
- `ebhelper_environment_info`: sort discovered slices deterministically, batch/paginate `DescribeTargetGroups` and `DescribeLoadBalancers`, bound polling sleep by remaining deadline, pass `IncludeDeleted: false` / filter `Terminated` environments, treat empty ASG name as `errNotFound`, deduplicate `TargetGroupARNs`, and reject malformed `ImportState` IDs with extra slashes
- `ebhelper_lb_attributes` / `ebhelper_alb_attributes` / `ebhelper_target_group_attributes`: fix ALB/NLB attribute docs, examples, existing-NLB acceptance test skip guards, non-empty key/map schema validators, and deterministic attribute key sorting
- `ebhelper_listener_attributes`: handle object-level unknown `mutual_authentication` in `ValidateConfig`, explicitly reset cleared `verify`-mode sub-fields (`"off"`/`false`), and keep AWS implicit defaults null on `ImportState`
- `ebhelper_asg_metrics_collection`: diff against `validMetrics` when transitioning from all-metrics to explicit mode, detect partial drift in all-metrics `Read()`, and remove state when all explicit metrics are externally disabled
- `ebhelper_asg_warm_pool`: enforce `int32` upper bounds, align `createWaitTimeout` to `5m`, tolerate transient throttling in `waitUntilWarmPoolGone`, and surface non-NotFound errors in `waitUntilWarmPoolGoneIfPendingDelete`
- `provider` / `awsclient`: cache `AssumeRole` credentials before initial `Retrieve`, reject `assume_role` without `role_arn` and unknown provider attributes, and isolate unit tests from IMDS
- `acctest`: pass configured `clients` into `CaptureEBSnapshotTree`, strip volatile EB health/timestamp fields, prune empty map ancestors over `nil`/missing parents in `Match`, and verify baseline restoration via `AssertMatch` across all `asg_*` acceptance test cleanups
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
