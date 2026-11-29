# AGENTS.md

Contributor guide for external coding agents working in `azylman/aerial`.

## 1. Repository Layout & Two-Repo Boundary

Aerial uses a strict two-repository architecture:
- **`azylman/aerial` (this repo)**: Generic, domain-agnostic engine. All code, prompts, schemas, and manifests must be reusable for any deployment.
- **`aerial-config` (private overlay)**: Holds user-specific `config.yaml`, persona rules, channel policies, custom skills, and Flux patches.

Top-level directories in `azylman/aerial`:
- `services/`: Core Go microservices (`eri`, `eri-restate`, `haro`, `coven`, `vanadis`, `synapse`, `console`, etc.).
- `mcp/`: Streamable HTTP MCP servers (`discord-mcp`, `docket-mcp`, `infisical-mcp`, `kernel-mcp`).
- `pkg/`: Shared Go libraries (including `pkg/pgtest`, `pkg/pubsub`, `pkg/tracing`).
- `k8s/`: Portable single-node `k3s` Kubernetes manifests.
- `images/`: `rules_oci` container image definitions (`images/BUILD.bazel`).
- `rules/`: Base engine system invariants and runtime rules.
- `.agents/skills/`: Built-in `SKILL.md` agent workflows.
- `scripts/`: Verification (`verify.sh`), PR/build automation, and code-health checks.
- `web/`: Shared frontend theme tokens (`web/theme/`).

## 2. Hard Invariants

- **Zero Personal Data**: Never commit real names, Discord handles, email addresses, home addresses, private cluster hostnames, or user-specific device/entity IDs.
- **Zero Plaintext Secrets**: Never commit API keys, tokens, webhook URLs, passwords, or GitHub PATs. Secrets are injected at runtime via Infisical and External Secrets Operator.
- **Declarative YAML Configuration**: Non-secret operational settings and feature flags belong in declarative YAML (`config.yaml` / `services/**/*.yaml` in `aerial-config`), not ad-hoc `os.Getenv` flags.
- **Declarative SQL Schema & Single-Service Ownership**: Define all PostgreSQL 19 + `pgvector` schema changes declaratively in `services/eri/pkg/db/schema.sql` using Ariga Atlas migrations. Imperative DDL (`ALTER TABLE`, `DROP TABLE`) in Go startup code is prohibited. Each table is owned and queried by a single service; cross-service interaction happens over HTTP/MCP APIs.

## 3. Go Service & Package Conventions

- **Single Root Module**: Root `go.mod` targeting **Go 1.27**.
- **Layered `internal/` Layout**:
  - `L0`: `config`, `model` (pure types and config structs)
  - `L1`: `store`, `clients` (database and external I/O)
  - `L2`: `service`, `mcp`, `tools` (domain logic and orchestration)
  - `L3`: `server`, `router` (HTTP/Restate transport)
- **Bootstrap & Injection**: Keep `package main` thin; wire dependencies via explicit constructor injection.
- **File Naming**: Avoid grab-bag filenames (`utils.go`, `helpers.go`, `common.go`). Name files after their domain responsibility.
- **Bazel Sync**: Keep `BUILD.bazel` and `images/BUILD.bazel` targets in sync when adding Go packages or binaries.

## 4. Verification & Testing

Stage all changes and run the repository verifier before committing:

```bash
git add -A
./scripts/verify.sh --staged
```

`verify.sh --staged` formats staged Go files with `gofmt` (and re-stages them), checks `AGENTS.md` / `GEMINI.md` / `rules/` size limits, runs `code-health`, `golangci-lint`, `check-deadcode.sh`, and Bazel `go_test` / `sh_test` coverage gates for affected targets.

For targeted unit tests:

```bash
go test -race ./...
```

- Keep tests hermetic and parallel-safe (`t.Parallel()`), with no external network or live cluster dependencies.
- Use `pkg/pgtest` for PostgreSQL-backed tests (must run as a non-root user).
- Mock only external boundaries (e.g. git, Docker, Discord REST), never the database.

## 5. Policy & Security

- Human PR workflow and local prerequisites: [CONTRIBUTING.md](CONTRIBUTING.md)
- Vulnerability reporting and security policy: [SECURITY.md](SECURITY.md)
