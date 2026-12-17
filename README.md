# terraform-provider-ebhelper

[![Tests](https://github.com/hche608/terraform-provider-ebhelper/actions/workflows/test.yml/badge.svg)](https://github.com/hche608/terraform-provider-ebhelper/actions/workflows/test.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/hche608/terraform-provider-ebhelper)](https://goreportcard.com/report/github.com/hche608/terraform-provider-ebhelper)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A Terraform provider that discovers AWS Elastic Beanstalk environment infrastructure and manages ASG properties that EB does not expose natively through Terraform.

## Why This Provider?

When managing Elastic Beanstalk with Terraform, you hit two problems:

1. **Chicken-and-egg discovery** — EB creates ASGs, target groups, and load balancers as side-effects. You can't reference them until the environment exists, and Terraform `data` sources fail on first apply because the resources don't exist yet during plan.

2. **ASG property gaps** — Some ASG settings (health check type, instance maintenance policy) can only be set on `aws_autoscaling_group`, which requires importing and managing the entire ASG lifecycle. EB would fight Terraform on every deployment.

This provider solves both:

- `ebhelper_environment_info` — a managed resource that discovers EB infrastructure **during apply** with polling/retry, then exposes attributes downstream
- `ebhelper_asg_*` / `ebhelper_lb_attributes` / `ebhelper_alb_attributes` / `ebhelper_target_group_attributes` / `ebhelper_listener_attributes` — **property patchers** that update specific ASG/LB/Target Group/Listener fields without taking ownership of the full EB-managed resource

For settings that already have native standalone resources (`aws_autoscaling_schedule`, `aws_autoscaling_policy`, etc.), just use the discovered `asg_name` directly — no need for this provider.

## Requirements

- [Terraform](https://www.terraform.io/downloads.html) >= 1.0
- [Go](https://golang.org/doc/install) >= 1.26 (for building from source)
- AWS credentials configured (standard credential chain)

## Installation

### From Source

```bash
git clone https://github.com/hche608/terraform-provider-ebhelper.git
cd terraform-provider-ebhelper
make install
```

This installs the binary to `~/.terraform.d/plugins/` for local use with `terraform init`.

### Using dev_overrides (skip `terraform init`)

Add to `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "registry.terraform.io/hche608/ebhelper" = "/path/to/terraform-provider-ebhelper"
  }
  direct {}
}
```

## Usage

```hcl
terraform {
  required_providers {
    ebhelper = {
      source  = "registry.terraform.io/hche608/ebhelper"
      version = "0.1.0"
    }
  }
}

provider "ebhelper" {
  region = "ap-southeast-2"

  # Optional: cross-account access
  assume_role {
    role_arn     = "arn:aws:iam::123456789012:role/CrossAccountRole"
    session_name = "terraform-ebhelper"
  }
}

# 1. Discover EB environment infrastructure
resource "ebhelper_environment_info" "app" {
  application_name = "my-app"
  environment_name = "my-app-env"
}

# 2. Configure ASG health check (ELB instead of default EC2)
resource "ebhelper_asg_health_check" "app" {
  asg_name                  = ebhelper_environment_info.app.asg_name
  health_check_type         = "ELB"
  health_check_grace_period = 300
}

# 3. Configure instance maintenance policy
resource "ebhelper_asg_instance_maintenance_policy" "app" {
  asg_name               = ebhelper_environment_info.app.asg_name
  min_healthy_percentage = 90
  max_healthy_percentage = 120  # Launch before terminate
}

# 4. Use discovered ASG name with native AWS resources
resource "aws_autoscaling_schedule" "scale_up" {
  autoscaling_group_name = ebhelper_environment_info.app.asg_name
  scheduled_action_name  = "scale-up-business-hours"
  recurrence             = "0 20 * * SUN-THU"
  desired_capacity       = 2
  min_size               = 2
  max_size               = 4
  time_zone              = "Pacific/Auckland"
}
```

## Resources

The provider exposes **17 resources** (1 deferred discovery resource and 16 non-owning attribute patchers):

| Resource | Purpose | Docs |
|----------|---------|------|
| `ebhelper_environment_info` | Deferred EB infrastructure discovery during apply | [docs](docs/resources/environment_info.md) |
| `ebhelper_asg_health_check` | ASG health check type and grace period | [docs](docs/resources/asg_health_check.md) |
| `ebhelper_asg_instance_maintenance_policy` | ASG instance maintenance policy (min/max healthy %) | [docs](docs/resources/asg_instance_maintenance_policy.md) |
| `ebhelper_asg_termination_policy` | ASG termination policies | [docs](docs/resources/asg_termination_policy.md) |
| `ebhelper_asg_default_cooldown` | ASG default cooldown period | [docs](docs/resources/asg_default_cooldown.md) |
| `ebhelper_asg_max_instance_lifetime` | ASG maximum instance lifetime | [docs](docs/resources/asg_max_instance_lifetime.md) |
| `ebhelper_asg_default_instance_warmup` | ASG default instance warmup period | [docs](docs/resources/asg_default_instance_warmup.md) |
| `ebhelper_asg_metrics_collection` | ASG CloudWatch metrics collection | [docs](docs/resources/asg_metrics_collection.md) |
| `ebhelper_asg_suspended_processes` | ASG suspended scaling processes | [docs](docs/resources/asg_suspended_processes.md) |
| `ebhelper_asg_warm_pool` | ASG warm pool configuration | [docs](docs/resources/asg_warm_pool.md) |
| `ebhelper_asg_instance_protection` | ASG new-instance scale-in protection | [docs](docs/resources/asg_instance_protection.md) |
| `ebhelper_asg_availability_zone_distribution` | ASG AZ capacity distribution strategy | [docs](docs/resources/asg_availability_zone_distribution.md) |
| `ebhelper_asg_capacity_reservation_specification` | ASG EC2 Capacity Reservation preference and targets | [docs](docs/resources/asg_capacity_reservation_specification.md) |
| `ebhelper_alb_attributes` | ALB attributes on EB-managed load balancers (kept for backward compatibility) | [docs](docs/resources/alb_attributes.md) |
| `ebhelper_lb_attributes` | Generic ELBv2 Load Balancer (ALB/NLB/GWLB) attributes, including NLB cross-zone | [docs](docs/resources/lb_attributes.md) |
| `ebhelper_target_group_attributes` | Target Group attributes on EB-managed ALB/NLB target groups | [docs](docs/resources/target_group_attributes.md) |
| `ebhelper_listener_attributes` | ALPN policy and mTLS on EB-managed ELBv2 listeners | [docs](docs/resources/listener_attributes.md) |

### ebhelper_environment_info

Discovers Elastic Beanstalk environment infrastructure during `terraform apply`. Acts as a deferred data source that resolves after the EB environment exists.

#### Inputs

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `application_name` | string | yes | — | EB application name |
| `environment_name` | string | yes | — | EB environment name |
| `polling_interval` | number | no | 10 | Seconds between discovery retries |
| `polling_timeout` | number | no | 300 | Max seconds to wait for discovery |

#### Outputs

| Name | Type | Description |
|------|------|-------------|
| `asg_name` | string | Active Auto Scaling Group name |
| `asg_arn` | string | ASG ARN |
| `all_asg_names` | list(string) | All ASGs (for debugging immutable deployments) |
| `target_group_arns` | list(string) | Target group ARNs attached to the ASG |
| `target_group_names` | list(string) | Target group names |
| `load_balancer_arns` | list(string) | Load balancer ARNs (de-duplicated) |
| `load_balancer_dns_names` | list(string) | Load balancer DNS names |
| `listener_arns` | list(string) | Listener ARNs attached to the load balancers |
| `instance_ids` | list(string) | EC2 instance IDs in the environment |
| `environment_id` | string | EB environment ID (e-xxxxxxxxxx) |
| `endpoint_url` | string | Environment endpoint URL |
| `platform_arn` | string | Platform ARN |
| `health_status` | string | Environment health status |
| `cname` | string | Environment CNAME |
| `launch_template_id` | string | Launch template ID used by the ASG |

---

### ebhelper_asg_health_check

Configures the health check type and grace period on an EB-managed ASG. On destroy, resets to `EC2` with 300s grace period.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `health_check_type` | string | yes | — | `EC2` or `ELB` |
| `health_check_grace_period` | number | no | 300 | Grace period in seconds |

---

### ebhelper_asg_instance_maintenance_policy

Configures the instance maintenance policy on an EB-managed ASG. On destroy, removes the policy.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `min_healthy_percentage` | number | yes | — | 0–100 |
| `max_healthy_percentage` | number | yes | — | 100–200 (100 = terminate-then-launch, >100 = launch-before-terminate) |

---

### ebhelper_asg_termination_policy

Configures termination policies on an EB-managed ASG. On destroy, resets to `["Default"]`.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `termination_policies` | list(string) | yes | — | Ordered list (`Default`, `OldestInstance`, `NewestInstance`, `OldestLaunchConfiguration`, `OldestLaunchTemplate`, `ClosestToNextInstanceHour`, `AllocationStrategy`) |

---

### ebhelper_asg_default_cooldown

Configures the default cooldown period on an EB-managed ASG. On destroy, resets to 300 seconds.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `cooldown_seconds` | number | yes | — | Default cooldown in seconds |

---

### ebhelper_asg_max_instance_lifetime

Configures the maximum instance lifetime on an EB-managed ASG. On destroy, sets to 0 (disabled).

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `max_instance_lifetime_seconds` | number | yes | — | 0 (disabled) or 86400–31536000 seconds |

---

### ebhelper_asg_default_instance_warmup

Configures the default instance warmup period on an EB-managed ASG. On destroy, sets to -1 (disabled).

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `warmup_seconds` | number | yes | — | Default instance warmup in seconds |

---

### ebhelper_asg_metrics_collection

Configures CloudWatch metrics collection on an EB-managed ASG. On destroy, disables the managed metrics (or all metrics if omitted).

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `granularity` | string | no | `"1Minute"` | Metric granularity (`1Minute`) |
| `metrics` | set(string) | no | — | Metrics to enable (omit for all metrics) |

---

### ebhelper_asg_suspended_processes

Suspends specified scaling processes on an EB-managed ASG. On destroy, resumes the managed processes.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `processes` | set(string) | yes | — | Scaling processes to suspend |

---

### ebhelper_asg_warm_pool

Configures a warm pool on an EB-managed ASG. On destroy, deletes the warm pool.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `pool_state` | string | no | `"Stopped"` | `Stopped`, `Running`, or `Hibernated` |
| `min_size` | number | no | `0` | Minimum instances in warm pool |
| `max_group_prepared_capacity` | number | no | — | Max prepared capacity (`-1` to clear) |
| `reuse_on_scale_in` | bool | no | `false` | Return instances to warm pool on scale-in |
| `force_delete` | bool | no | `true` | Force-delete warm pool on destroy |

---

### ebhelper_asg_instance_protection

Configures `NewInstancesProtectedFromScaleIn` on an EB-managed ASG. On destroy, resets to `false`.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `protect_from_scale_in` | bool | yes | — | Protect newly launched instances from scale-in |

---

### ebhelper_asg_availability_zone_distribution

Configures Availability Zone capacity distribution strategy on an EB-managed ASG. On destroy, resets to `balanced-best-effort`.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `capacity_distribution_strategy` | string | yes | — | `balanced-only`, `balanced-best-effort`, or `reservations-then-balanced` |

---

### ebhelper_asg_capacity_reservation_specification

Configures EC2 Capacity Reservation preferences and targets on an EB-managed ASG. On destroy, resets to `default`.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `asg_name` | string | yes | — | ASG name (ForceNew) |
| `capacity_reservation_preference` | string | yes | — | `capacity-reservations-only`, `capacity-reservations-first`, `none`, or `default` |
| `capacity_reservation_ids` | set(string) | no | — | Target Capacity Reservation IDs |
| `capacity_reservation_resource_group_arns` | set(string) | no | — | Target Capacity Reservation resource group ARNs |

---

### ebhelper_alb_attributes

Manages selected ALB attributes on an EB-created Application Load Balancer (only tracks attributes specified in configuration). Kept for backward compatibility; prefer `ebhelper_lb_attributes` for NLB/GWLB or new configurations.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `load_balancer_arn` | string | yes | — | ALB ARN (ForceNew) |
| `attributes` | map(string) | yes | — | Map of ALB attribute key-value pairs |

---

### ebhelper_lb_attributes

Manages selected ELBv2 Load Balancer attributes on an EB-created ALB, NLB, or GWLB, including `load_balancing.cross_zone.enabled` (only tracks attributes specified in configuration).

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `load_balancer_arn` | string | yes | — | ELBv2 Load Balancer ARN (ForceNew) |
| `attributes` | map(string) | yes | — | Map of load balancer attribute key-value pairs |

---

### ebhelper_target_group_attributes

Manages selected Target Group attributes on an EB-created ALB or NLB Target Group (only tracks attributes specified in configuration).

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `target_group_arn` | string | yes | — | Target Group ARN (ForceNew) |
| `attributes` | map(string) | yes | — | Map of Target Group attribute key-value pairs |

---

### ebhelper_listener_attributes

Manages ALPN policy and mutual authentication (mTLS) on an EB-created ELBv2 Listener without clobbering certificates or default actions. On destroy, resets managed fields to `None` / `off`.

| Name | Type | Required | Default | Description |
|------|------|----------|---------|-------------|
| `listener_arn` | string | yes | — | Listener ARN (ForceNew) |
| `alpn_policy` | string | no | — | `HTTP1Only`, `HTTP2Only`, `HTTP2Optional`, `HTTP2Preferred`, or `None` |
| `mutual_authentication` | object | no | — | mTLS block (`mode`, `trust_store_arn`, `advertise_trust_store_ca_names`, `ignore_client_certificate_expiry`) |

## How It Works

```
EB Environment Created
        │
        ▼
ebhelper_environment_info (discovers ASG via EB API with polling)
        │
        ├──► asg_name ──► ebhelper_asg_health_check
        ├──► asg_name ──► ebhelper_asg_instance_maintenance_policy
        └──► asg_name ──► aws_autoscaling_schedule (native)
```

All in a **single `terraform apply`** — no two-phase apply needed.

## Development

```bash
# Build
make build

# Run tests
make test

# Install locally
make install

# Run acceptance tests (requires AWS credentials)
make testacc

# Generate and validate Terraform Registry documentation
make docs
make docs-validate
```

### Project Structure

```
├── internal/
│   ├── acctest/         # Acceptance test helpers and Snapshot + Match framework
│   ├── awsclient/       # AWS client interfaces and factory
│   ├── mocks/           # testify/mock implementations
│   ├── provider/        # Provider definition and resource registration
│   ├── testdata/        # Captured AWS API JSON fixtures
│   └── resources/
│       ├── environment_info/                       # Discovery resource
│       ├── asg_health_check/                       # Health check patcher
│       ├── asg_instance_maintenance_policy/        # Maintenance policy patcher
│       ├── asg_termination_policy/                 # Termination policy patcher
│       ├── asg_default_cooldown/                   # Default cooldown patcher
│       ├── asg_max_instance_lifetime/              # Max instance lifetime patcher
│       ├── asg_default_instance_warmup/            # Default instance warmup patcher
│       ├── asg_metrics_collection/                 # Metrics collection patcher
│       ├── asg_suspended_processes/                # Suspended processes patcher
│       ├── asg_warm_pool/                          # Warm pool patcher
│       ├── asg_instance_protection/                # Instance protection patcher
│       ├── asg_availability_zone_distribution/     # AZ distribution patcher
│       ├── asg_capacity_reservation_specification/ # Capacity reservation patcher
│       ├── alb_attributes/                         # ALB attributes alias (backward-compatible)
│       ├── lb_attributes/                          # Generic ELBv2 Load Balancer attributes patcher
│       ├── target_group_attributes/                # Target group attributes patcher
│       └── listener_attributes/                    # Listener ALPN & mTLS patcher
├── docs/                # Generated Terraform Registry documentation
├── templates/           # tfplugindocs templates
├── examples/            # Provider, resource, and local-test HCL examples
├── cmd/debug/           # CLI tool for testing discovery locally
├── main.go
└── GNUmakefile
```

## License

Apache License 2.0 — see [LICENSE](LICENSE) for details.
