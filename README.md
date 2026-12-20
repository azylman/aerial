<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/theme/aerial-mark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="web/theme/aerial-mark-light.svg" />
    <img alt="Aerial XVX V-Fin Crest" src="web/theme/aerial-mark.svg" width="72" />
  </picture>
  <h1>Aerial</h1>
  <p><strong>A personal AI agent for builders: self-hosted, with its own Kubernetes app stack and closed-loop CI/CD software factory.</strong></p>
  <p>
    <a href="https://github.com/azylman/aerial/actions/workflows/docker-publish.yml"><img src="https://img.shields.io/github/actions/workflow/status/azylman/aerial/docker-publish.yml?branch=main&style=flat-square&label=ci" alt="CI status" /></a>
    <a href="https://aerial.zylman.com/#/docs"><img src="https://img.shields.io/badge/docs-handbook-cba6f7?style=flat-square" alt="Documentation" /></a>
    <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/azylman/aerial?style=flat-square" alt="Go version" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-a6e3a1?style=flat-square" alt="License: Apache-2.0" /></a>
  </p>
  <p>
    <a href="https://aerial.zylman.com/">Website</a> &middot;
    <a href="https://aerial.zylman.com/#/docs">Docs</a> &middot;
    <a href="https://aerial.zylman.com/#quickstart">Quickstart</a> &middot;
    <a href="https://aerial.zylman.com/#software-factory">Software Factory</a> &middot;
    <a href="https://aerial.zylman.com/#comparison">Comparison</a> &middot;
    <a href="https://aerial.zylman.com/#security">Security</a> &middot;
    <a href="https://aerial.zylman.com/#tech-stack">Tech Stack</a> &middot;
    <a href="https://aerial.zylman.com/#faq">FAQ</a>
  </p>
</div>

<p align="center">
  <img alt="Aerial in Discord opening PR #4143 to update this README's tagline, with an inline build card tracking live container deploy health checks" src=".github/assets/discord-pr-workflow.jpg" width="380" align="top" />
  &nbsp;&nbsp;
  <img alt="Aerial in Discord surfacing a proactive restock alert from email with browser-checkout and one-time virtual card options" src=".github/assets/discord-restock-alert.jpg" width="380" align="top" />
  <br />
  <sub><em>Driving Aerial directly from Discord—shipping verified PRs with live inline build and deploy progress (left) and catching inbox restock alerts with browser-checkout and virtual-card options (right).</em></sub>
</p>

Aerial is a self-hosted personal AI agent that lives in Discord (plus voice and phone calls) and ships with its own Kubernetes app stack and continuous CI/CD software factory on your own hardware:

- **Daily-Driver Personal Agent:** Talk to Aerial in Discord, voice, or phone—powered under the hood by your existing **Claude Code**, **Codex**, **Antigravity**, or **Muse** subscription (hot-swappable anytime)—with cross-session memory, durable schedules and event watches, and headless browser tools.
- **Multi-Agent Ready:** Run one primary assistant or multiple sibling agents across different harnesses and personas on the same cluster—sharing one Discord gateway, memory store, and dependency-aware task list while isolating each agent with its own permissions.
- **Autonomous Software Factory (CI/CD):** Turns requests into dependency-ordered Pull Requests, runs CI and automated code review, automatically repairs failing branches, and rolls merged changes straight onto your cluster—for your own apps, agent tools, and Aerial itself.
- **Self-Hosted Homelab App Stack:** Apps Aerial builds run directly on your Kubernetes cluster alongside Aerial, with relational + vector storage, durable workflows, event queues, secrets sync, LAN/edge ingress, and full observability wired out of the box.
- **Sandboxed Execution by Default:** Agent tools run inside isolated containers with read-only repo mounts, secret scrubbing, and pre-tool hooks instead of directly on your host.

---

## Quickstart

### Desktop App & CLI (Local VM)

Install the Aerial desktop app (macOS/Windows) or CLI (Linux) to boot a local `k3s` cluster inside a managed VM:

**macOS & Linux**

```bash
curl -fsSL https://aerial.zylman.com/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://aerial.zylman.com/install.ps1 | iex
```

Click **Start** in **Aerial** (or run `aerial up` on Linux), then open `http://127.0.0.1:30090/setup` to connect Discord, GitHub, and your AI engine (`claude`, `codex`, `agy`, or `muse`). All installers verify `SHA256SUMS` against the latest [GitHub Release](https://github.com/azylman/aerial/releases); see [Using & Customizing](https://aerial.zylman.com/#/docs/using-and-customizing) for manual `aerial-config` overrides.

### Bare-Host Linux

Install directly onto a Linux host without a VM:

```bash
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash
```

See [Cluster Bootstrap](https://aerial.zylman.com/#/docs/getting-started/cluster-bootstrap) for multi-node HA, GPU/kiosk pinning, and TLS.

### Google Cloud (1-Click)

[Open in Cloud Shell](https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt) to run [`deploy/gcp/cloudshell/launch.sh`](deploy/gcp/cloudshell/launch.sh) on a pre-baked golden image with zero public ports (tear down with [`teardown.sh`](deploy/gcp/cloudshell/teardown.sh)).

---

## How It Fits Together

- **Generic engine repo (`azylman/aerial`)**: Ships the core services, Kubernetes base manifests, built-in skills, and tool servers with zero personal data.
- **Your private config repo (`aerial-config`)**: Holds your models, channels, persona rules, custom skills, and manifests to deploy your own apps and tools alongside Aerial.
- **Managed Kubernetes runtime**: Runs the Discord gateway, durable workflow engine, memory store, scheduler, and optional sibling agents inside isolated containers—each with its own engine, persona, and scoped Kubernetes ServiceAccount RBAC—instead of directly on your host.
- **Continuous deployment loop**: Merged Pull Requests in your config, engine, or sidecar repos build and reconcile automatically onto your cluster—no manual restarts or SSH deploys.

See [Architecture Deep-Dive](https://aerial.zylman.com/#/docs/architecture) for the full repository layout, service topology, and message flow.

---

## Tech Stack

Aerial glues together proven, self-hosted open-source infrastructure rather than reinventing fragile wrappers:

| Layer | Components |
| --- | --- |
| **Application & UI** | **Go** (core services, CLI), **React + TypeScript + Vite** (Console, Setup Wizard, docs), **Wails v3** (macOS/Windows desktop app) |
| **Cluster & Delivery** | **k3s**, **NGINX Gateway Fabric** (Kubernetes Gateway API), **Tailscale Funnel**, **Flux**, `git-sync`, **Lima** / **WSL2** (desktop VMs) |
| **State & Messaging** | **CloudNativePG** (**PostgreSQL 19** + `pgvector`), **Atlas** (declarative migrations), **Restate** (durable execution), **NATS JetStream** |
| **Software Factory & CI** | **Vikunja** (dependency-aware task graph), **Bazel** (remote-cached builds), **GitHub Actions**, **roborev** (automated diff review) |
| **Secrets & Isolation** | **Infisical**, **CNCF External Secrets Operator**, **Kubernetes** (`ServiceAccount` RBAC / `SubjectAccessReview`, `NetworkPolicy`) |
| **Observability** | **VictoriaMetrics**, **VictoriaLogs**, **VictoriaTraces**, **OpenTelemetry Collector**, **Fluent Bit**, **Perses** |
| **Agent Tools** | **Kernel** (sandboxed headful Chromium with live view), **Twilio + Gemini Live** (phone & SMS), **Stripe Link** (one-time virtual cards), **1Password CLI** (agent credential handoff) |

---

## Security & Guardrails

- **Credential-Injecting Egress Proxy**: Agents never hold GitHub tokens in their environment or `.git/config`; a NetworkPolicy-gated egress proxy injects credentials in memory and runs fail-closed secret scanning on every git push packfile and API write.
- **Scoped Kubernetes RBAC & Secrets**: Each service and agent runs under its own ServiceAccount and least-privilege RBAC role, with Infisical and External Secrets Operator syncing only the secrets that service needs.
- **Read-Only Mounts & Pre-Tool Hooks**: Live repositories mount read-only (`:ro`) so edits go through disposable clones and Pull Requests, while compiled Go pre-tool hooks block hazardous commands and credential reads before execution.
- **Subprocess Scrubbing & Redaction**: Agent harnesses spawn with credentials stripped from their environment, and outbound messages, logs, and traces pass through automatic secret redaction.

Read the full threat model in [Security & Guardrails](https://aerial.zylman.com/#/docs/security).

---

## Documentation

Explore the [Aerial Website](https://aerial.zylman.com/) for interactive use cases, the [competitor comparison matrix](https://aerial.zylman.com/#comparison), and the documentation handbook:

- **[Getting Started](https://aerial.zylman.com/#/docs/getting-started)** — Closed-loop thesis, single-node bootstrap, and multi-node overlays.
- **[Using & Customizing](https://aerial.zylman.com/#/docs/using-and-customizing)** — Multi-engine CLI hot-swapping, building and deploying your own apps, scheduling, skills, and MCP servers.
- **[Day-2 Operations](https://aerial.zylman.com/#/docs/operations)** — Built-in web dashboards (Console, Restate, Perses, Infisical), observability, and backups.
- **[Security & Guardrails](https://aerial.zylman.com/#/docs/security)** — Read-only workspaces, secret scrubbing, pre-tool hooks, and admin boundaries.
- **[Architecture Deep-Dive](https://aerial.zylman.com/#/docs/architecture)** — Two-repo layout, gateway routing, Restate + NATS JetStream, task graphs, and multi-PR orchestration.
- **[Reference](https://aerial.zylman.com/#/docs/reference)** — Built-in tools, MCP endpoints, configuration schema, and CLI reference.

---

## Contributing, Security & License

- **Contributing**: See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, testing expectations, and two-repository boundaries.
- **Security**: Report vulnerabilities privately via GitHub Security Advisories as described in [SECURITY.md](SECURITY.md).
- **License**: Licensed under the [Apache License 2.0](LICENSE).
