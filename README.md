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
    <a href="https://aerial.zylman.com/#faq">FAQ</a>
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

Install the Aerial desktop app (macOS or Windows) or CLI (Linux) to boot a local `k3s` cluster:

**macOS & Linux:**

```bash
curl -fsSL https://aerial.zylman.com/install.sh | bash
```

**Windows (PowerShell):**

```powershell
irm https://aerial.zylman.com/install.ps1 | iex
```

Click **Start** in **Aerial** (or run `aerial up` on Linux), then open `http://127.0.0.1:30090/setup` to connect Discord, GitHub, and your AI engine in the browser. All installers verify `SHA256SUMS` against the latest [GitHub Release](https://github.com/azylman/aerial/releases).

- **Bare-host Linux server:** `curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash` (see [Cluster Bootstrap](https://aerial.zylman.com/#/docs/getting-started/cluster-bootstrap) for multi-node HA, GPU/kiosk pinning, and TLS).
- **Google Cloud (1-click):** [![Open in Cloud Shell](https://gstatic.com/cloudssh/images/open-btn.svg)](https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt) runs [`deploy/gcp/cloudshell/launch.sh`](deploy/gcp/cloudshell/launch.sh) on a pre-baked golden image with zero public ports (tear down with [`teardown.sh`](deploy/gcp/cloudshell/teardown.sh)).
- **Switching engines & day-2 config:** Pick `agy`, `claude`, `codex`, or `muse` in the Setup Wizard, or read [Using & Customizing](https://aerial.zylman.com/#/docs/using-and-customizing) for manual `aerial-config` overrides.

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

Read the full threat model in [Security & Guardrails](https://aerial.zylman.com/#/docs/security).

---

## Documentation

Explore the [Aerial Website](https://aerial.zylman.com/) for interactive use cases, the [competitor comparison matrix](https://aerial.zylman.com/#comparison), and the documentation handbook:

- **[Getting Started](https://aerial.zylman.com/#/docs/getting-started)** — Closed-loop thesis, single-node bootstrap, and multi-node overlays.
- **[Using & Customizing](https://aerial.zylman.com/#/docs/using-and-customizing)** — Multi-engine CLI hot-swapping, channels, skills, MCP servers, and memory.
- **[Day-2 Operations](https://aerial.zylman.com/#/docs/operations)** — Built-in web dashboards (Console, Restate, Perses, Infisical), observability, and backups.
- **[Security & Guardrails](https://aerial.zylman.com/#/docs/security)** — Read-only workspaces, secret scrubbing, pre-tool hooks, and admin boundaries.
- **[Architecture Deep-Dive](https://aerial.zylman.com/#/docs/architecture)** — Two-repo GitOps, gateway routing, Restate + NATS JetStream, task graphs, and multi-PR orchestration.
- **[Reference](https://aerial.zylman.com/#/docs/reference)** — Built-in tools, MCP endpoints, configuration schema, and CLI reference.

---

## Contributing, Security & License

- **Contributing**: See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, testing expectations, and two-repository boundaries.
- **Security**: Report vulnerabilities privately via GitHub Security Advisories as described in [SECURITY.md](SECURITY.md).
- **License**: Licensed under the [Apache License 2.0](LICENSE).
