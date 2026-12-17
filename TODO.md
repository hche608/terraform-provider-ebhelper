# TODO

Verified remaining gaps and milestones for `terraform-provider-ebhelper` as of `main` (`397e6e1`) plus `tfplugindocs` synchronization.

## 1. In-Flight / Release Pipeline Milestones

- [ ] **Cut `v0.2.0` release** (and optional `v0.1.1` dry-run tag if needed):
  - Verify `GPG_PRIVATE_KEY` and `PASSPHRASE` repository secrets compatibility in `.github/workflows/release.yml` (`crazy-max/ghaction-import-gpg@v7` + `.goreleaser.yml` `signs`).
  - Run full live acceptance tests (`make testacc`) against a real AWS Elastic Beanstalk environment.
  - Finalize `CHANGELOG.md` `[Unreleased]` items into a dated `[0.2.0]` release entry and push the `v0.2.0` tag.
- [ ] **Post-merge Terraform Registry verification**:
  - After merging the `tfplugindocs` PR and cutting a `v*` tag, verify the Terraform Registry renders `docs/index.md` and all 16 `docs/resources/*.md` pages cleanly (`tfplugindocs` generation, `examples/`, `templates/`, and CI drift/validate checks are now in place).

## 2. Resource & AWS API Feature Gaps

- [ ] **`ebhelper_target_group_attributes` sparse map update/delete behavior** (`internal/resources/target_group_attributes/resource.go`):
  - `Read()` only tracks keys present in state/config, `Update()` calls `ModifyTargetGroupAttributes` only for keys in the new plan (removing a key from `attributes` stops tracking it without resetting it on AWS), and `Delete()` is a no-op because AWS defaults vary by protocol and target type.
  - Decide whether to document this permanently as intentional non-owning behavior or implement per-protocol/target-type default resets on key removal and destroy.
- [ ] **`ebhelper_listener_attributes` remaining ELBv2 capabilities** (`internal/resources/listener_attributes/resource.go`, `internal/awsclient/client.go`):
  - `mutual_authentication` currently exposes `mode`, `trust_store_arn`, `advertise_trust_store_ca_names`, and `ignore_client_certificate_expiry`, but does not expose `ClientCertificateIdentityFilters` (or `MutualAuthenticationAttributes` identity filter rules).
  - `ELBClient` wraps `ModifyListener` only; ELBv2 `ModifyListenerAttributes` / `DescribeListenerAttributes` (e.g., `routing.http.response.*`, `tcp.idle_timeout.seconds`) are not yet wrapped or exposed.
- [ ] **Remaining ASG patcher / `UpdateAutoScalingGroup` optional fields** (`internal/resources/asg_*`, `internal/awsclient/client.go`):
  - `UpdateAutoScalingGroup` optional fields not currently exposed by any `ebhelper_asg_*` resource: `Context`, `SkipZonalShiftValidation`, and `TrafficSources`.
  - Instance-level scale-in protection (`SetInstanceProtection`) is distinct from `NewInstancesProtectedFromScaleIn` (already managed by `ebhelper_asg_instance_protection`).
  - Note: `PutLifecycleHook`, `PutScheduledUpdateGroupAction`, and `CreateOrUpdateTags` already have standalone native resources in `hashicorp/aws` (`aws_autoscaling_lifecycle_hook`, `aws_autoscaling_schedule`, `aws_autoscaling_group_tag`) and remain out of scope per provider guardrails.

## 3. Testing, Tooling & Maintainability Gaps

- [ ] **`EBHELPER_ACC_EPHEMERAL=1` mode in `internal/acctest/acctest.go`**:
  - `ephemeralEBConfig` currently configures `IamInstanceProfile` and `LoadBalancerType = "application"`, but does not set `aws:ec2:vpc` (`VPCId`, `Subnets`, `ELBSubnets`) via `ResolveVPCAndSubnets` or an EB `ServiceRole`. Ephemeral EB environment creation can fail in AWS accounts without a default VPC or with stricter EB service-role/launch-template requirements.
- [ ] **`cmd/debug/main.go` and manual test examples**:
  - `cmd/debug/main.go` hardcodes `"ap-southeast-2"`, `"my-app"`, and `"my-app-env"` instead of reading CLI flags or environment variables.
  - `examples/local-test/main.tf` and `examples/shared-alb-test/main.tf` pin `version = "0.1.0"` and `region = "ap-southeast-2"`.
- [ ] **CI & static analysis coverage** (`.github/workflows/test.yml`):
  - `TF_ACC=1` acceptance tests (`*_acc_test.go`) are not executed in GitHub Actions (require live AWS credentials).
  - CI runs `go vet`, `gofmt`, `go test`, `go build`, and `tfplugindocs` validate/drift checks, but does not run `golangci-lint`.
