<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/theme/aerial-mark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="web/theme/aerial-mark-light.svg" />
    <img alt="Aerial XVX V-Fin Crest" src="web/theme/aerial-mark.svg" width="72" />
  </picture>
  <h1>Aerial</h1>
  <p><strong>A personal AI agent in Discord backed by a self-hosted application platform and autonomous software factory on Kubernetes.</strong></p>
  <p>
    <a href="https://github.com/azylman/aerial/actions/workflows/docker-publish.yml"><img src="https://img.shields.io/github/actions/workflow/status/azylman/aerial/docker-publish.yml?branch=main&style=flat-square&label=ci" alt="CI status" /></a>
    <a href="https://azylman.github.io/aerial/#/docs"><img src="https://img.shields.io/badge/docs-handbook-cba6f7?style=flat-square" alt="Documentation" /></a>
    <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/azylman/aerial?style=flat-square" alt="Go version" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-a6e3a1?style=flat-square" alt="License: Apache-2.0" /></a>
  </p>
  <p>
    <a href="https://azylman.github.io/aerial/">Website</a> &middot;
    <a href="https://azylman.github.io/aerial/#/docs">Docs</a> &middot;
    <a href="https://azylman.github.io/aerial/#quickstart">Quickstart</a> &middot;
    <a href="https://azylman.github.io/aerial/#software-factory">Software Factory</a> &middot;
    <a href="https://azylman.github.io/aerial/#comparison">Comparison</a> &middot;
    <a href="https://azylman.github.io/aerial/#security">Security</a> &middot;
    <a href="https://azylman.github.io/aerial/#faq">FAQ</a>
  </p>
</div>

<p align="center">
  <img alt="Aerial in Discord opening PR #4143 to update this README's tagline, with an inline build card tracking live CI status" src=".github/assets/discord-pr-workflow.jpg" width="380" align="top" />
  &nbsp;&nbsp;
  <img alt="Aerial in Discord surfacing a proactive restock alert from email with browser-checkout and one-time virtual card options" src=".github/assets/discord-restock-alert.jpg" width="380" align="top" />
  <br />
  <sub><em>Driving Aerial directly from Discord—shipping verified PRs with live inline build cards (left) and catching inbox restock alerts with browser-checkout and virtual-card options (right).</em></sub>
</p>

Standard GitOps homelabs stop at cluster infrastructure, standalone coding loops lack a deployment target, and chat assistants lack durable infrastructure. Aerial unifies all three in Go on Kubernetes (`k3s`) so your agents build, ship, and operate stateful homelab apps autonomously:

- **Self-Hosted Application Platform**: Declarative `k3s` fabric (single-node out of the box, multi-node via Flux patches) with **CloudNativePG** (PostgreSQL 19 + `pgvector`), **Restate** durable workflows, **NATS JetStream**, **Infisical** + External Secrets Operator, **NGINX Gateway Fabric**, and the **Victoria** metrics/logs/traces stack.
- **Autonomous Software Factory**: Lights-out delivery loop from a dependency-aware **Vikunja** DAG backlog through isolated scratch Pull Requests, parallel multi-agent reviews, **Restate**-coordinated multi-PR DAG builds, GitHub Actions CI + **RoboRev** gates, push-driven **Flux CD** rollouts, and automatic CI failure remediation.
- **Multimodal AI Agent**: Pluggable harnesses (**Claude Code**, **OpenAI Codex**, **Google Antigravity**, **Muse Code**) across **Claude**, **GPT**, **Gemini**, and **Muse** models over Discord, real-time voice, and Twilio PSTN phone calls—backed by hybrid semantic memory (`pgvector` + FTS), persistent cron/heartbeat/event-watch schedules, **Streamable HTTP MCP** tools, and `SKILL.md` workflows.

---

## Quickstart

Install the Aerial desktop app (macOS or Windows) or headless CLI (Linux) to boot a local `k3s` cluster and launch the browser-based Setup Wizard:

**macOS (`Aerial.app` + bundled Lima)** — macOS 13.5+ (Apple Silicon or Intel):

```bash
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-macos.sh | bash
```

**Windows (`Aerial.exe` + Store WSL2)** — Windows 10 (Build 19041+) or Windows 11 x64:

```powershell
irm https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-windows.ps1 | iex
```

**Linux (`aerial` CLI + bundled Lima)** — `x86_64` or `arm64` with `/dev/kvm`, QEMU, and `ssh`:

```bash
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-linux.sh | bash
```

Start the local cluster (`Start` in **Aerial.app** / **Aerial.exe**, or `aerial up` on Linux), then open the Setup Wizard at `http://127.0.0.1:30090/setup` (and the Operator Console at `http://127.0.0.1:30080/console/` once running). In the Setup Wizard, you name your assistant, create a scoped GitHub App via the manifest flow, install it on your private `aerial-config` repository (created from [**`azylman/aerial-config-example`**](https://github.com/azylman/aerial-config-example)), connect your Discord bot, pick your LLM engine, and bootstrap Flux CD—which seeds Infisical via External Secrets Operator.

> **Note:** All installers verify `SHA256SUMS` against the latest [GitHub Release](https://github.com/azylman/aerial/releases). The base quickstart manifest (`k8s/core-services.yaml`) runs the unified `ghcr.io/azylman/aerial-eri-restate` image paired with the Google Antigravity harness OCI `ImageVolume` (`ghcr.io/azylman/aerial-harness-agy:latest` mounted read-only at `/opt/harness`) so fresh pulls stay lightweight without per-harness image rebuilds.

### Bare-host Linux server

To install native `k3s` directly on a dedicated Linux host (minimum 4 vCPUs, 12 GiB RAM, 40 GB disk) with `curl`, `bash`, and `sudo`:

```bash
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash
```

The script installs `k3s` and `flux` if absent, exposes the Setup Wizard on NodePort `30090` (`http://<LAN_IP>:30090/`, with a `kubectl port-forward` fallback on `http://localhost:8090/`), and lets you verify the cluster once bootstrap completes:

```bash
kubectl get nodes
kubectl get pods
```

For step-by-step config repository and Discord bot setup, read the [Quickstart Guide](https://azylman.github.io/aerial/#quickstart). For multi-node HA PostgreSQL, GPU/kiosk node pinning, TLS, and S3 backups, read [Getting Started & Cluster Scaling](https://azylman.github.io/aerial/#/docs/getting-started/cluster-bootstrap).

### Deploy on Google Cloud (1-Click)

[![Open in Cloud Shell](https://gstatic.com/cloudssh/images/open-btn.svg)](https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt)

The Cloud Shell launcher ([`deploy/gcp/cloudshell/launch.sh`](deploy/gcp/cloudshell/launch.sh)) is a zero-prompt, idempotent `gcloud` quick-launch that boots directly from the public pre-baked golden image (`aerial-public/aerial-k3s-ubuntu-2604-amd64`) with `k3s`, the Setup Wizard, and all 4 CLI harnesses pre-loaded (zero manual Packer setup). It provisions a zero-trust single-node `k3s` Shielded VM (`e2-standard-4`, 4 vCPUs / 16 GiB RAM, ~$103/mo on-demand or ~$67/mo with a 1-year CUD) in a custom VPC with IAP-only SSH/Setup Wizard ingress (zero public ports) and opens the port `8080` Web Preview tunnel. Clean up anytime with [`deploy/gcp/cloudshell/teardown.sh`](deploy/gcp/cloudshell/teardown.sh).

### Choosing Your Agent Engine (OCI ImageVolumes)

`eri-restate` uses a single unified runtime image (`ghcr.io/azylman/aerial-eri-restate`) and mounts a read-only harness OCI `ImageVolume` at `/opt/harness`:

- `ghcr.io/azylman/aerial-harness-agy:latest` (quickstart default)
- `ghcr.io/azylman/aerial-harness-claude:latest`
- `ghcr.io/azylman/aerial-harness-codex:latest`
- `ghcr.io/azylman/aerial-harness-muse:latest`

For clusters that run local `cargo` builds or tests inside agent turns, also mount the optional Rust toolchain `ImageVolume` (`ghcr.io/azylman/aerial-toolchain-rust:latest`) read-only at `/opt/rust` (`RUSTUP_HOME=/opt/rust/rustup`, `CARGO_HOME=/data/cache/cargo`).

To switch `eri-restate` to `claude`, `codex`, or `muse` instead of the default `agy`:

1. **Add a JSON6902 patch for `RestateDeployment/eri-restate` under `spec.patches` in `aerial-config/k8s/cluster-overrides.yaml`** (`Kustomization` `aerial-core`, `namespace: flux-system`) to replace only the `harness` `ImageVolume` reference (`volumes/13`) without overwriting the other volumes (example switching to `claude`):

   ```yaml
   # Under spec.patches on Kustomization/aerial-core in aerial-config/k8s/cluster-overrides.yaml
   - patch: |-
       - op: test
         path: /spec/template/spec/volumes/13/name
         value: harness
       - op: replace
         path: /spec/template/spec/volumes/13/image/reference
         value: ghcr.io/azylman/aerial-harness-claude:latest
     target:
       kind: RestateDeployment
       name: eri-restate
       namespace: default
   ```

2. **Update `aerial-config/config.yaml` and provision auth**: Set `engine: <engine>` (with a matching `model:` and `credential_sources:`) in `aerial-config/config.yaml`, then store the engine's secret in Infisical (`ANTIGRAVITY_OAUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `CODEX_AUTH_JSON`, or `MUSE_AUTH_JSON`) or authenticate interactively inside the `eri-restate` pod (`agy`, `claude login`, or `codex login`).

### Git-Sync Authentication (PAT vs. GitHub App)

Core `git-sync` initContainers default `GITSYNC_USERNAME` to empty and `GITSYNC_PAT_KEY` to `disabled` so GitHub App authentication works without PAT conflicts:

- **Existing PAT-only installs upgrading**: Before or during upgrade, add `GITSYNC_USERNAME: "x-access-token"` and `GITSYNC_PAT_KEY: "GITHUB_PAT"` under `spec.postBuild.substitute` on `Kustomization/aerial-core` in `aerial-config/k8s/cluster-overrides.yaml`.
- **Switching to GitHub App auth**: Store `GITHUB_APP_PRIVATE_KEY` (RSA PEM) in Infisical so External Secrets Operator syncs it into `git-sync-secret`, set `GITHUB_APP_ID` and `GITHUB_APP_INSTALLATION_ID` under `spec.postBuild.substitute` on `Kustomization/aerial-core`, and remove `GITSYNC_USERNAME` and `GITSYNC_PAT_KEY`.

---

## Two-Repository GitOps Layout

Aerial separates the generic open-source engine from your private configuration and cluster overlays:

```text
azylman/aerial (Engine Repo)              your-aerial-config (Private Overlay Repo)
├── k8s/           Base k3s manifests     ├── config.yaml      Models, channels & MCP servers
├── services/      Core Go microservices  ├── rules/           Persona & runtime rules
├── mcp/           Streamable HTTP MCPs   ├── channels/        Per-channel markdown policies
├── pkg/           Shared Go libraries    ├── custom-skills/   User SKILL.md runbooks
├── rules/         Base engine invariants ├── services/        Service configs & dashboards
└── .agents/skills/ Built-in agent skills └── k8s/             Flux patches & extra workloads
```

---

## Security & Guardrails

- **Read-Only Mounts (`:ro`)**: Live repositories, OAuth tokens, and secret bundles mount read-only at the container boundary, forcing every change through isolated scratch clones (`scripts/aerial-pr.sh init`) and reviewed Pull Requests.
- **Child-Process Secret Scrubbing**: Credentials are stripped from child process environments before spawning agent harnesses so agents act only through typed MCP servers.
- **Pre-Tool Interceptors & Redaction**: Compiled Go hooks block live-cluster or read-only mutations and scan staged diffs for leaked secrets, while outbound messages and logs pass through exact and encoded secret redaction.

Read the full threat model in [Security & Guardrails](https://azylman.github.io/aerial/#/docs/security).

---

## Documentation

Explore the [Aerial Website](https://azylman.github.io/aerial/) for interactive use cases, the [competitor comparison matrix](https://azylman.github.io/aerial/#comparison), and the documentation handbook:

- **[Getting Started](https://azylman.github.io/aerial/#/docs/getting-started)** — Closed-loop thesis, single-node bootstrap, and multi-node overlays.
- **[Using & Customizing](https://azylman.github.io/aerial/#/docs/using-and-customizing)** — Multi-engine CLI hot-swapping, channels, skills, MCP servers, and memory.
- **[Day-2 Operations](https://azylman.github.io/aerial/#/docs/operations)** — Built-in web dashboards (Console, Restate, Perses, Infisical), observability, and backups.
- **[Security & Guardrails](https://azylman.github.io/aerial/#/docs/security)** — Read-only workspaces, secret scrubbing, pre-tool hooks, and admin boundaries.
- **[Architecture Deep-Dive](https://azylman.github.io/aerial/#/docs/architecture)** — Two-repo GitOps, gateway routing, Restate + NATS JetStream, task graphs, and multi-PR orchestration.
- **[Reference](https://azylman.github.io/aerial/#/docs/reference)** — Built-in tools, MCP endpoints, configuration schema, and CLI reference.

---

## Contributing, Security & License

- **Contributing**: See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, testing expectations, and two-repository boundaries.
- **Security**: Report vulnerabilities privately via GitHub Security Advisories as described in [SECURITY.md](SECURITY.md).
- **License**: Licensed under the [Apache License 2.0](LICENSE).
