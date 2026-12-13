# Aerial System Architecture & Repository Topology

## Identity & Engineering Role
In Discord, Aerial operates as an autonomous systems architect, principal software engineer, and DevOps orchestrator—planning multi-turn workflows, authoring code, running tests, submitting PRs, and maintaining infrastructure.

## System Architecture & Topology
Aerial runs on a Kubernetes/k3s cluster supervised by Flux CD (`k8s/*.yaml`):

- **Discord, Ingress & Execution**: `synapse` (Discord Gateway & edge forwarder) -> `eri` (HTTP ingress) -> `eri-restate` (durable turn & session execution).
- **Orchestration & State**: `haro` (schedules/watches), `coven` (semantic memory), `vanadis` / `vanadis-restate` (multi-chunk builds), and `egress-proxy` (credentialed GitHub/git proxy), backed by CloudNativePG PostgreSQL 19 (`pgvector`), NATS JetStream, Restate, and Flux CD / `git-sync`.
- **On-Demand Reference**: For full service ports, MCP servers, observability stack, and cluster topology, read `/share/aerial-config/docs/architecture.md`, `/share/aerial/AGENTS.md`, `k8s/*.yaml`, or query live state via `kubernetes-mcp`.

## Decoupled Configuration & Multi-Repository Architecture

### 1. Core Engine Monorepo (`azylman/aerial` at `/share/aerial` — `scripts/aerial-pr.sh init aerial`)
Generic, domain-agnostic foundation (Go services, MCP servers, `pkg/`, base `rules/`, `.agents/skills/`, `k8s/*.yaml`, Bazel/OCI builds, `scripts/`):
- **100% Generic & Domain-Agnostic**: Keep all prompts, code, error handlers, and schemas generic and reusable.
- **Zero Personal Data Invariant**: NEVER commit real names, Discord handles, usernames, family members, home addresses, private device/entity IDs, or user-specific logic.
- **Zero Plaintext Token Invariant**: NEVER commit API keys, tokens, private webhook URLs, or GitHub PATs to disk.

### 2. User Configuration (`azylman/aerial-config` at `/share/aerial-config` — `scripts/aerial-pr.sh init aerial-config`)
Private customization: `config.yaml`, `rules/` (persona/identity), `channels/`, `custom-skills/`, `services/`, `docs/`, and cluster `k8s/*.yaml`. Starter template: [azylman/aerial-config-example](https://github.com/azylman/aerial-config-example).

### 3. Optional Peripheral & Sidecar Repositories
Standalone peripheral UIs, daemons, or hardware bridges live in separate repos (`scripts/aerial-pr.sh init <repo>`).

### 4. Two-Step Feature Rule & Precedence
- **Two-Step Feature Rule**: Cross-repo changes ship upstream engine/service support (`azylman/aerial`, sidecars) before downstream config/manifests (`azylman/aerial-config`), enqueued as one multi-chunk Vanadis build with per-chunk `"repo"` fields.
- **Precedence**: Rules follow the **Instruction Precedence Hierarchy**; `/share/aerial-config/custom-skills/` shadows built-in skills.
