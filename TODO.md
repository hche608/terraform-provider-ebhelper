# TODO

Comprehensive per-component status and verified remaining gaps for `terraform-provider-ebhelper` (after pre-`v0.2.0` review fixes on top of `main` `825c9ca`).

## 1. Release & Registry Milestones

- [ ] **Cut `v0.2.0` release**:
  - Verify `GPG_PRIVATE_KEY` and `PASSPHRASE` repository secrets in `.github/workflows/release.yml` (`crazy-max/ghaction-import-gpg@v7` + `.goreleaser.yml` `signs`).
  - Push the `v0.2.0` tag (`CHANGELOG.md` `[0.2.0]` entry is prepared).
- [ ] **Post-merge Terraform Registry verification**:
  - After cutting a `v*` tag, verify the Terraform Registry renders `docs/index.md` and all 17 `docs/resources/*.md` pages cleanly.

## 2. Provider & AWS Client (`internal/provider/`, `internal/awsclient/`)

- [ ] **Provider-level default tags / retry / endpoint overrides** (`internal/provider/provider.go`, `internal/awsclient/client.go`):
  - `Config` only exposes `region` and `assume_role` (`role_arn`, `session_name`, `external_id`); custom `endpoint` / `sts_region` / AWS SDK retry tuning are not yet exposed.
- [ ] **Shared `TestAcc` coverage for `assume_role`**:
  - `applyAssumeRoleConfig` (`RoleSessionName`, `ExternalID`) is unit-tested in `internal/awsclient/assume_role_test.go`, but there is no live `TestAcc` exercising STS `AssumeRole`.

## 3. Resource-by-Resource Gap Breakdown

### `ebhelper_environment_info` (`internal/resources/environment_info/`)

- [ ] **Read-time ASG/ELBv2 refresh**: `Read()` (`resource.go`) calls `discoverOnce` and removes state on `errNotFound`, but does not expose a data-source equivalent (`data.ebhelper_environment_info`) for already-provisioned environments.
- [ ] **Blue/green & immutable deployment ASG selection**: `discovery.go` selects `resources.AutoScalingGroups[0]` as `asg_name` and logs a warning when multiple ASGs exist; there is no optional filter/selector when multiple ASGs are present during an immutable/blue-green deploy.

### `ebhelper_alb_attributes` (`internal/resources/alb_attributes/`, `internal/resources/lb_attributes/`)

- [ ] **Deprecation / migration path**: `ebhelper_alb_attributes` now delegates to the shared `lb_attributes` implementation (`internal/resources/lb_attributes/`) alongside `ebhelper_lb_attributes`; decide whether to deprecate `ebhelper_alb_attributes` in a future minor/major release or keep it as an alias.
- [ ] **Sparse map update/delete behavior**: Removing a key from `attributes` or destroying the resource stops tracking it in state without resetting the attribute on AWS, because ELBv2 defaults vary by load balancer type and IP address type.

### `ebhelper_lb_attributes` (`internal/resources/lb_attributes/`)

- [ ] **Sparse map update/delete behavior**: Shares the `lb_attributes` implementation with `ebhelper_alb_attributes`; removing a key from `attributes` or destroying the resource stops tracking it in state without resetting the attribute on AWS, because ELBv2 defaults vary by load balancer type (ALB vs NLB) and IP address type.
- [ ] **Existing-ALB `TestAcc` path**: `TestAccLBAttributes_existingNLB` (`internal/resources/lb_attributes/resource_acc_test.go`) skips non-NLB existing environments (toggling `load_balancing.cross_zone.enabled` to `"false"` only works on NLB), and `TestAccLBAttributes_ephemeralALB` covers ALB attributes via a temporary ALB.

### `ebhelper_target_group_attributes` (`internal/resources/target_group_attributes/`)

- [ ] **Sparse map update/delete behavior** (`internal/resources/target_group_attributes/resource.go`):
  - `Read()` only tracks keys present in state/config, `Update()` calls `ModifyTargetGroupAttributes` only for keys in the new plan (removing a key stops tracking it without resetting it on AWS), and `Delete()` is a no-op because AWS defaults vary by protocol and target type.
  - Decide whether to document this permanently as intentional non-owning behavior or implement per-protocol/target-type default resets on key removal and destroy.
- [ ] **Existing-ALB `TestAcc` path**: `TestAccTargetGroupAttributes_existingNLB` (`resource_acc_test.go`) skips non-NLB existing environments, and `TestAccTargetGroupAttributes_ephemeralALB` covers ALB attributes via a temporary ALB/TG; an existing-ALB `TestAcc` is not present when `EBHELPER_ACC_ENV` uses an NLB.

### `ebhelper_listener_attributes` (`internal/resources/listener_attributes/`)

- [ ] **Remaining `ModifyListener` / `MutualAuthenticationAttributes` fields** (`internal/resources/listener_attributes/resource.go`):
  - `mutual_authentication` exposes `mode`, `trust_store_arn`, `advertise_trust_store_ca_names`, and `ignore_client_certificate_expiry`, but does not expose `ClientCertificateIdentityFilters` (mutual auth identity filter rules).
- [ ] **`ModifyListenerAttributes` / `DescribeListenerAttributes`** (`internal/awsclient/client.go`, `internal/resources/listener_attributes/`):
  - `ELBClient` wraps `ModifyListener` only; ELBv2 `ModifyListenerAttributes` and `DescribeListenerAttributes` (e.g., `routing.http.response.*`, `tcp.idle_timeout.seconds`) are not yet wrapped or exposed.

### `ebhelper_asg_health_check` (`internal/resources/asg_health_check/`)

- [ ] **Destroy reset assumption**: `Delete()` resets `HealthCheckType` to `"EC2"` and `HealthCheckGracePeriod` to `300`, which may differ from an EB environment configured with `aws:autoscaling:asg` or ELB health checks if destroyed independently of EB.

### `ebhelper_asg_instance_maintenance_policy` (`internal/resources/asg_instance_maintenance_policy/`)

- [ ] **No open code bugs**: `ValidateConfig` enforces `0..100`, `100..200`, and `max - min <= 100`; `Delete()` resets `-1/-1` and ignores missing ASGs.

### `ebhelper_asg_termination_policy` (`internal/resources/asg_termination_policy/`)

- [ ] **No open code bugs**: `Delete()` resets `TerminationPolicies` to `["Default"]` and ignores missing ASGs.

### `ebhelper_asg_default_cooldown` (`internal/resources/asg_default_cooldown/`)

- [ ] **Destroy reset assumption**: `Delete()` resets `DefaultCooldown` to `300` (AWS default), even if the ASG originally had a different EB-configured cooldown.

### `ebhelper_asg_max_instance_lifetime` (`internal/resources/asg_max_instance_lifetime/`)

- [ ] **No open code bugs**: `Delete()` resets `MaxInstanceLifetime` to `0` (disabled) and ignores missing ASGs.

### `ebhelper_asg_default_instance_warmup` (`internal/resources/asg_default_instance_warmup/`)

- [ ] **No open code bugs**: `Read()` maps AWS `nil` to `-1`, `Delete()` resets to `-1` and ignores missing ASGs.

### `ebhelper_asg_instance_protection` (`internal/resources/asg_instance_protection/`)

- [ ] **Scope limit**: Manages `NewInstancesProtectedFromScaleIn` only; per-instance protection (`SetInstanceProtection`) is not exposed.

### `ebhelper_asg_metrics_collection` (`internal/resources/asg_metrics_collection/`)

- [ ] **Granularity expansion**: Only `"1Minute"` is currently supported by AWS Auto Scaling and validated in schema.

### `ebhelper_asg_suspended_processes` (`internal/resources/asg_suspended_processes/`)

- [ ] **Live `TestAcc` drift/resume caution**: Resuming/suspending EB-critical processes (`Terminate`, `Launch`, `HealthCheck`) during acceptance tests must avoid disrupting live EB instances; currently tested with safe processes (`AZRebalance`, `ScheduledActions`).

### `ebhelper_asg_warm_pool` (`internal/resources/asg_warm_pool/`)

- [ ] **Hibernated / non-zero `min_size` live `TestAcc`**: Live `TestAccASGWarmPool_basic` tests `Stopped` with `min_size = 0`; `Running` / `Hibernated` / `min_size > 0` with real warm pool instances are only unit-tested.

### `ebhelper_asg_availability_zone_distribution` (`internal/resources/asg_availability_zone_distribution/`)

- [ ] **No open code bugs**: `Delete()` resets to `balanced-best-effort` and ignores missing ASGs.

### `ebhelper_asg_capacity_reservation_specification` (`internal/resources/asg_capacity_reservation_specification/`)

- [ ] **Resource group / ARN target live `TestAcc`**: `capacity_reservation_target` (`capacity_reservation_ids`, `capacity_reservation_resource_group_arns`) is unit-tested; live `TestAcc` covers preference updates without provisioning a dedicated Capacity Reservation.

## 4. Uncovered AWS Auto Scaling / ELBv2 / EB Capabilities

- [ ] **Uncovered `UpdateAutoScalingGroupInput` fields** (`internal/resources/asg_*`, `internal/awsclient/client.go`):
  - `AvailabilityZoneImpairmentPolicy`
  - `DeletionProtection`
  - `InstanceLifecyclePolicy`
  - `CapacityRebalance`
  - `SkipZonalShiftValidation`
  - `Context`
  - Note: `UpdateAutoScalingGroupInput` does not have a `TrafficSources` field (traffic source attachment uses `AttachTrafficSources` / `DetachTrafficSources` and is already covered natively by `aws_autoscaling_traffic_source_attachment`).
- [ ] **Additional ASG / ELBv2 APIs**:
  - Instance-level scale-in protection (`SetInstanceProtection`).
  - ELBv2 listener attributes (`ModifyListenerAttributes` / `DescribeListenerAttributes`).
  - ELBv2 listener mTLS `ClientCertificateIdentityFilters`.
  - ELBv2 target group `ModifyTargetGroup` (health check / matcher settings without full TG ownership).
  - ELBv2 load balancer `SetSecurityGroups`, `ModifyCapacityReservation`, and `ModifyIpPools`.
- [ ] **Out-of-scope native `hashicorp/aws` resources** (keep out of scope per provider guardrails):
  - `aws_autoscaling_lifecycle_hook` (`PutLifecycleHook`), `aws_autoscaling_schedule` (`PutScheduledUpdateGroupAction`), `aws_autoscaling_policy` (`PutScalingPolicy`), `aws_autoscaling_notification` (`PutNotificationConfiguration`), and `aws_autoscaling_group_tag` (`CreateOrUpdateTags`).

## 5. Cross-Cutting Testing, Tooling, Examples & CI

- [ ] **`EBHELPER_ACC_EPHEMERAL=1` mode in `internal/acctest/acctest.go`**:
  - `ephemeralEBConfig` configures `IamInstanceProfile` and `LoadBalancerType = "application"`, but does not set `aws:ec2:vpc` (`VPCId`, `Subnets`, `ELBSubnets`) via `ResolveVPCAndSubnets` or an EB `ServiceRole`. Ephemeral EB environment creation can fail in AWS accounts without a default VPC or with stricter EB service-role/launch-template requirements.
- [ ] **`cmd/debug/main.go` and manual test examples**:
  - `cmd/debug/main.go` hardcodes `"ap-southeast-2"`, `"my-app"`, and `"my-app-env"` instead of reading CLI flags or environment variables, and exits 0 after logging errors instead of exiting non-zero.
  - Ephemeral `TestAcc` runs (`before == nil`) skip `acctest.StateCheckMatch` assertions in `internal/acctest/snapshot.go`.
  - `examples/local-test/main.tf` and `examples/shared-alb-test/main.tf` hardcode `region = "ap-southeast-2"` (provider constraints are aligned at `ebhelper` `0.2.0` and `hashicorp/aws` `~> 6.0`).
- [ ] **CI & static analysis coverage** (`.github/workflows/test.yml`, `GNUmakefile`):
  - `TF_ACC=1` acceptance tests (`*_acc_test.go`) are not executed in GitHub Actions (require live AWS credentials).
  - CI runs `go vet`, `gofmt`, `go test`, `go build`, and `tfplugindocs` validate/drift checks, but does not run `golangci-lint`.
  - `.agent/specs/eb-helper-provider/tasks.md` Tasks 10 & 12 (remaining spec/doc polish items) remain open for final wrap-up.
