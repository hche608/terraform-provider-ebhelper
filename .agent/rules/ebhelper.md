---
trigger: always_on
---

# terraform-provider-ebhelper

Terraform provider (Go, Terraform Plugin Framework, AWS SDK v2) that discovers AWS Elastic Beanstalk environment infrastructure during apply and patches ASG/ALB settings that EB does not expose natively.

## Scope & Guardrails (Do Not Cross)

`ebhelper` is strictly a **deferred discovery + non-owning attribute patcher** for Elastic Beanstalk-created AWS resources:

- **In scope**:
  - Discovering EB-created infrastructure during `apply` (`ebhelper_environment_info`).
  - Patching individual attributes on EB-created AWS resources (ASG, ALB/TG, etc.) that cannot be configured via `aws_elastic_beanstalk_environment` option settings or standalone `aws`/`awscc` resources without taking lifecycle ownership.
  - Managing Terraform state only for those patched attributes (Create, Read drift detection, Update, Delete reset-to-default).
- **Out of scope (NEVER cross)**:
  - **No full lifecycle ownership**: Never create, import, or destroy EB-managed resources (ASGs, ALBs, Target Groups, EC2 instances). Never replicate `aws_autoscaling_group` or `aws_lb`.
  - **No duplicating native standalone resources**: Do not add resources for settings already supported standalone by `aws`/`awscc` (e.g., `aws_autoscaling_schedule`, `aws_autoscaling_policy`, `aws_autoscaling_lifecycle_hook`, `aws_autoscaling_notification`). Users pass `ebhelper_environment_info.<name>.asg_name` to those directly.
  - **No mutating EB environments**: Never call Elastic Beanstalk `UpdateEnvironment` or manage EB option settings—that belongs to `aws_elastic_beanstalk_environment`.

Before adding any new resource, verify it passes all three checks above.

## Structure

- `main.go` — provider server entry point (`registry.terraform.io/hche608/ebhelper`)
- `internal/provider/` — provider config (`region`, `assume_role`) and resource registration
- `internal/awsclient/` — AWS client factory (`EBClient`, `ASGClient`, `ELBClient` interfaces)
- `internal/mocks/` — mock AWS clients for unit tests
- `internal/testdata/` — captured AWS API JSON fixtures (`dedicated-alb/`, `shared-alb/`)
- `internal/resources/` — one package per resource (`model.go`, `resource.go`, tests):
  - `environment_info` (also `discovery.go`, `resource_acc_test.go`)
  - `alb_attributes`
  - `asg_default_cooldown`
  - `asg_default_instance_warmup`
  - `asg_health_check`
  - `asg_instance_maintenance_policy`
  - `asg_max_instance_lifetime`
  - `asg_termination_policy`
- `docs/` — provider and resource documentation (`index.md`, `resources/*.md`)
- `.agent/specs/eb-helper-provider/` — initial design/requirements/tasks specs migrated from `.kiro` (covers the first 3 resources; the remaining 5 resources were added afterward)

## Commands

- Build: `make build` (`go build -o terraform-provider-ebhelper`)
- Install locally: `make install` (installs to `~/.terraform.d/plugins/`)
- Lint: `go vet ./...` and `gofmt -l .`
- Unit tests: `make test` (`go test ./... -count=1 -v`)
- Acceptance tests (real AWS): `make testacc` (`TF_ACC=1 go test ./... -count=1 -v -run TestAcc`)

## Conventions

- Follow `gofmt`, `go vet`, and add doc comments on all exported types and functions.
- Prefix error messages with the resource name.
- Unit-test new behavior with mocked AWS interfaces (`internal/mocks/`, `internal/testdata/`).
- Update `docs/` when changing provider or resource schemas.
