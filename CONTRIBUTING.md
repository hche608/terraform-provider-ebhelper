# Contributing to terraform-provider-ebhelper

Thank you for your interest in contributing! This document provides guidelines and instructions for contributing.

## Getting Started

1. Fork the repository
2. Clone your fork locally
3. Create a feature branch from `main`
4. Make your changes
5. Run tests to ensure nothing is broken
6. Submit a pull request

## Development Setup

### Prerequisites

- Go 1.26+ (or use [mise](https://mise.jdx.dev/) which manages the Go version automatically)
- Terraform CLI (for manual testing)

### Building

```bash
make build
```

### Running Tests

```bash
make test
```

### Installing Locally

```bash
make install
```

This places the binary in `~/.terraform.d/plugins/` so Terraform can find it.

## Code Guidelines

- Follow standard Go conventions (`gofmt`, `go vet`)
- All exported types and functions must have doc comments
- Use the existing code patterns as a reference
- Add unit tests for new functionality
- Keep error messages descriptive and prefixed with the resource name

## Testing

### Unit Tests

Unit tests use mocked AWS interfaces (`TestUnit*`) and run without AWS credentials:

```bash
make test
```

### Acceptance Tests

Acceptance tests (`TestAcc*`) run against real AWS APIs and are not run in CI by default. Configure AWS credentials (`AWS_PROFILE`, `AWS_REGION` defaulting to `ap-southeast-2`) and choose one of two modes:

1. **Existing Elastic Beanstalk environment mode** (targets an existing environment without creating or destroying it; if the environment does not use an ALB, `TestAccALBAttributes_basic` provisions a temporary internal `tf-acc-ebhelper-*` ALB and security group in the resolved VPC/subnets and destroys them after the test):

   ```bash
   AWS_PROFILE=my-profile AWS_REGION=ap-southeast-2 EBHELPER_ACC_APP=my-app EBHELPER_ACC_ENV=my-env make testacc
   ```

   Optional overrides for the temporary ALB fallback: `EBHELPER_ACC_VPC_ID` and `EBHELPER_ACC_SUBNET_IDS` (comma-separated, at least 2 distinct AZs). If unset, the default VPC (or sole VPC) and one subnet per AZ are discovered automatically.

2. **Ephemeral minimal Elastic Beanstalk mode** (creates and destroys a `tf-acc-ebhelper-<rand>` application and ALB-backed environment per test):

   ```bash
   TF_ACC=1 AWS_PROFILE=my-profile AWS_REGION=ap-southeast-2 \
     EBHELPER_ACC_EPHEMERAL=1 \
     make testacc
   ```

If an ephemeral test run is interrupted, clean up any orphaned `tf-acc-ebhelper-*` environments with the sweeper:

```bash
TF_ACC=1 AWS_PROFILE=my-profile go test ./internal/acctest -sweep=ap-southeast-2 -v
```

## Pull Request Process

1. Update documentation if you're changing public-facing behavior
2. Add or update tests to cover your changes
3. Ensure `go vet ./...` passes cleanly
4. Ensure `go test ./... -count=1` passes
5. Keep commits focused and well-described
6. Reference any related issues in your PR description

## Reporting Issues

- Use GitHub Issues for bug reports and feature requests
- Include Terraform version, provider version, and relevant configuration
- For bugs, include expected vs actual behavior and any error messages

## License

By contributing, you agree that your contributions will be licensed under the Apache License 2.0.
