# Contributing to Aerial

Thank you for your interest in contributing to `azylman/aerial`!

## Two-Repository Separation

Aerial uses a strict two-repository architecture:

- **`azylman/aerial` (this repository)**: The generic, domain-agnostic engine containing Go microservices (`services/`), MCP servers (`mcp/`), shared libraries (`pkg/`), base Kubernetes manifests (`k8s/`), built-in skills (`.agents/skills/`), and verification scripts (`scripts/`).
- **`aerial-config` (private user overlay)**: Holds user-specific configuration (`config.yaml`), persona rules, channel policies, custom skills, and cluster-specific Flux patches.

All contributions to `azylman/aerial` must remain **100% generic and reusable** for any deployment.

## Strict Repository Invariants

- **Zero Personal Data**: Never commit real names, Discord handles, email addresses, home addresses, private cluster hostnames, or user-specific device/entity IDs.
- **Zero Plaintext Secrets**: Never commit API keys, tokens, webhook URLs, passwords, or GitHub PATs. Secrets are managed at runtime via Infisical and External Secrets Operator.

## Local Development Prerequisites

- **Go 1.27**
- **Bazel** (for `MODULE.bazel` builds and OCI image targets)
- **`golangci-lint`** (required by `./scripts/verify.sh` when Go packages are modified)
- **PostgreSQL 19 with `pgvector`** (`initdb` and `pg_ctl` for `pkg/pgtest` database-backed tests; must run as a non-root user)
- **Git**

See `images/base/toolchain.Dockerfile` (`base-toolchain` and `github-runner` stages) for the reference CI environment setup.

Run the repository verification script on staged changes before committing:

```bash
git add -A
./scripts/verify.sh --staged
```

## Testing & Formatting Expectations

- Format all Go code with `gofmt`.
- Add or update unit tests for any behavioral change (`go test ./...` or targeted package tests).
- Keep tests hermetic and parallel-safe (`t.Parallel()` where appropriate), without relying on external network access or live cluster state.
- Ensure Kubernetes manifests and YAML templates are valid YAML.

## External & Fork Pull Request Workflow

1. Fork `azylman/aerial` and create a feature branch from `main`.
2. Make your changes, stage them with `git add`, run `./scripts/verify.sh --staged` and relevant tests locally (note that `verify.sh` may reformat and re-stage Go files), and then commit with a clear message.
3. Open a Pull Request against `main` using the PR template.
4. **CI & Review**: Automated CI checks on fork PRs run without repository secrets. A maintainer must approve workflow runs and review the PR before it can be merged.
