<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/theme/aerial-mark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="web/theme/aerial-mark-light.svg" />
    <img alt="Aerial XVX V-Fin Crest" src="web/theme/aerial-mark.svg" width="96" />
  </picture>
</p>

# Aerial

Aerial is a **self-hosted application platform**, **autonomous software factory**, and **AI agent** written in Go for Kubernetes (`k3s`). It runs out of the box on a single node and scales across multi-node clusters with specialized hardware roles (GPU inference, NVMe storage, and touch kiosks).

> **Explore the Documentation**: Read the [Aerial Docs](https://azylman.github.io/aerial/#/docs) for the 30-page, 6-section Diátaxis documentation, interactive architecture diagrams, and operational specifications.

Standard GitOps homelabs stop at cluster infrastructure, standalone coding orchestrators lack a deployment target, and chat assistants lack durable infrastructure. Aerial unifies all three into a closed loop so **your agent builds, ships, and operates stateful applications on your homelab autonomously**:

1. **Self-Hosted Application Platform**: Provides a declarative Kubernetes compute fabric, LAN and edge gateway routing, centralized secret management, durable workflow state machines, persistent event streaming, relational and vector storage, and unified metrics, logs, and distributed tracing.
2. **Autonomous Software Factory**: Runs a lights-out, spec-to-production delivery loop (*DAG Backlog → Multi-Agent Plan & Review → Durable Multi-PR Rollout → GitHub Actions CI & LLM Review → Self-Healing Flux GitOps*) on platform primitives—moving features from dependency-tracked issues through isolated scratch Pull Requests, GitHub Actions CI, automated code review, and push-driven GitOps rollouts with proactive CI failure remediation.
3. **AI Agent**: Runs pluggable agent harnesses (**Claude Code**, **OpenAI Codex**, **Google Antigravity**, and **Muse Code** across **Claude**, **GPT**, **Gemini**, and **Muse** models) connected to your workflows, homelab, and software factory over Discord, real-time voice, and phone calls—automating browser errands, calendars, and persistent cron, heartbeat, and event-watch schedules with hybrid semantic memory, **Model Context Protocol (MCP)** connectors, and custom `SKILL.md` workflows.

---

## Tech Stack

| Layer | Technologies & Role |
| :--- | :--- |
| **Language & Cluster Runtime** | **Go 1.27** microservices on **Kubernetes (`k3s`)** (single-node out of the box or multi-node with optional **NixOS Colmena** provisioning and **Spegel** P2P OCI registry caching) |
| **Networking & Ingress** | **NGINX Gateway Fabric** (Kubernetes Gateway API for LAN apps and external edge webhooks) and **CoreDNS** (internal service discovery) |
| **Databases & State** | **CloudNativePG** (**PostgreSQL 19** + **`pgvector`** for relational state, vector embeddings, and hybrid RRF search) and **Valkey 9** (caching) |
| **Workflows & Event Bus** | **Restate** (RocksDB-backed durable execution for workflow and virtual object state machines) and **NATS JetStream** (durable event streams, webhook fan-out, and work-queue job consumers) |
| **Secrets Governance** | **Infisical** + **External Secrets Operator** (centralized vault syncing scoped Kubernetes Secrets in-memory with zero plaintext disk persistence) |
| **Observability** | **VictoriaMetrics** (TSDB) + **`vmalert`** (MAD anomaly and alert rules), **Fluent Bit** + **VictoriaLogs** (LogsQL log analytics, 60-day retention), **VictoriaTraces** (OTLP distributed tracing, 30-day retention), **Grafana**, **Headlamp** (Kubernetes/Flux UI), and **Prometheus Exporters** (**Kubelet / cAdvisor**, **Node Exporter**, **CloudNativePG**) |
| **Software Factory & GitOps** | **Vikunja** (DAG issue and backlog graph), **GitHub Actions CI & Automated Code Review** (`check_run`, `workflow_run`, `pull_request`, and `push` webhooks with automated RoboRev review gates), **Ariga Atlas** (declarative SQL schema migrations), and **Flux CD** (webhook-driven push GitOps) |
| **Agent Core & Memory** | Configurable CLI execution engines (**Claude Code**, **OpenAI Codex**, **Google Antigravity (`agy`)**, and **Muse Code**), **Cosine + IDF-BM25 (`pgvector` + FTS) Cognitive Memory** (semantic fact extraction, reinforcement, dreaming consolidation, and procedural skill synthesis), **Streamable HTTP MCP Servers**, **`SKILL.md` Workflows** (`agentskills.io`), and **AgentsView** (web transcript and trace inspector) |
| **Voice, Telephony & Browser Automation** | **Discord Gateway/REST**, **Real-Time Voice** (with optional STT/TTS sidecars), **Twilio PSTN** (inbound/outbound voice calls), **Kernel Browser** (headful CDP browser control), **1Password CLI** (scoped vault credential retrieval), and **Stripe Link** (`@stripe/link-cli` one-time virtual payment tokens) |

---

## Single-Node k3s Quickstart

Deploy Aerial on a single `k3s` node with no custom node labels or hardware affinity, then scale to multi-node clusters using declarative Flux patches.

### Prerequisites

- A fresh Linux host with `curl`, `bash`, and `sudo` (or root) access (recommended minimum: 4 vCPUs, 12 GiB RAM, 40 GB disk to avoid `Insufficient cpu` during initial operator/core rollout and rolling surges).
- A GitHub account to host your private `aerial-config` repository.
- A Discord account with permission to create applications and invite bots to a server.

### 1. Create a GitHub Personal Access Token
1. Open **GitHub Settings** > **Developer settings** > **Personal access tokens**.
2. Create a **Classic** token with the `repo` scope (or a **Fine-grained** token with **Repository access** set to **All repositories**, **Administration** read/write, **Contents** read/write, and **Metadata** read-only).
3. Copy the token (`GITHUB_PAT`). The bootstrap script uses `GITHUB_PAT` in memory to generate your private configuration repository from [**`azylman/aerial-config-example`**](https://github.com/azylman/aerial-config-example) and register Flux CD deploy keys.

### 2. Create and Invite a Discord Bot
1. Open the [Discord Developer Portal](https://discord.com/developers/applications), click **New Application**, and select the **Bot** tab.
2. Click **Reset Token** and copy the bot token (`DISCORD_BOT_TOKEN`).
3. Under **Privileged Gateway Intents**, enable **Message Content Intent** (and **Server Members Intent** if you use role-based policies).
4. Open **OAuth2** > **URL Generator**, select the `bot` scope, and grant **Send Messages**, **Read Message History**, **Create Public Threads**, **Send Messages in Threads**, **Manage Threads**, **Attach Files**, and **Add Reactions**.
5. Open the generated invite URL to add the bot to your Discord server.
6. Enable **Developer Mode** in Discord and copy your Discord User ID for `admin_users` in `config.yaml`.

### 3. Run the Quickstart Bootstrap Script

Run the bootstrap command on your Linux host. The script prompts for `GITHUB_PAT` and `DISCORD_BOT_TOKEN` if they are not already exported in your environment:

```bash
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash
```

The script resolves your GitHub username, creates your private `aerial-config` repository from [**`azylman/aerial-config-example`**](https://github.com/azylman/aerial-config-example) if missing, installs `k3s` (with Traefik disabled so **NGINX Gateway Fabric** handles ingress) and `flux` if absent from `PATH`, seeds `Secret/aerial-bootstrap-secrets`, bootstraps Flux CD, waits for the execution worker pod, and connects to the agent authentication CLI. In-cluster `Job/infisical-bootstrap` and **External Secrets Operator** initialize Infisical, derive `AERIAL_CONFIG_REPO_URL` from `GitRepository/flux-system`, create `Secret/infisical-universal-auth`, sync credentials into Infisical, and delete `Secret/aerial-bootstrap-secrets`.

**Expected output:** The script finishes by launching the `agy` authentication prompt inside the execution worker pod. After authenticating, confirm the node and pods are healthy:

```bash
kubectl get nodes
kubectl get pods
```

`kubectl get nodes` reports `Ready`, core pods report `Running` or `Completed`, and your bot replies when mentioned in Discord.

### Scaling to Multi-Node Clusters (`aerial-config` Overlays)
Base manifests in `aerial/k8s/` use portable single-node defaults (single-instance PostgreSQL, no `nodeSelector` constraints, HTTP-only routes). To scale across a multi-node homelab without forking base manifests, layer Flux Kustomization `spec.patches` in `aerial-config/k8s/cluster-overrides.yaml`:
- **PostgreSQL High Availability**: Patch `Cluster/postgres-19` (fronted by `Service/postgres`) to `spec.instances: 2` with node anti-affinity across NVMe storage nodes.
- **Hardware & Role Pinning**: Attach `nodeSelector` and taint/toleration rules to schedule GPU inference sidecars on GPU nodes, databases on storage nodes, and display workloads on touch kiosks.
- **Nightly Database Backups**: Single-node base manifests suspend nightly backups (`ScheduledBackup/postgres-19-nightly-backup` with `spec.suspend: true`) since base `Cluster/postgres-19` declares no default object storage. To enable backups, configure your S3/B2 bucket under `spec.backup.barmanObjectStore` on `Cluster/postgres-19` and patch `ScheduledBackup/postgres-19-nightly-backup` with `spec.suspend: false`.
- **TLS & Custom Domains**: Patch `Gateway/lan-gateway` with Let's Encrypt HTTPS listeners and custom domain `HTTPRoute` rules.
- **Shared NAS Mounts**: Attach SMB or NFS CSI volumes across worker nodes.

---

## System Architecture & Two-Repository GitOps

Aerial cleanly separates reusable platform, software factory, and agent infrastructure from your personal configuration using a decoupled **Two-Repository GitOps Architecture**:

- **Engine Repository (`azylman/aerial`)**: Generic, domain-agnostic foundation containing the Go microservices, MCP servers, base Kubernetes manifests, pre-provisioned Grafana dashboards, built-in engineering skills, and verification scripts.
- **User Configuration Repository (`<GITHUB_USERNAME>/<AERIAL_CONFIG_REPO>`)**: Private overlay repository holding your `config.yaml`, persona and runtime `rules/`, per-channel instructions (`channels/`), custom workflow skills (`custom-skills/`), and site-specific Kubernetes Kustomization patches (`k8s/`). Start from the [**`azylman/aerial-config-example`**](https://github.com/azylman/aerial-config-example) template.

```text
azylman/aerial (Engine Repo)              your-aerial-config (Private Overlay Repo)
├── k8s/           Base k3s manifests     ├── config.yaml      Models, channels & MCP servers
├── services/      Core Go microservices  ├── rules/           Persona & runtime rules
├── mcp/           Streamable HTTP MCPs   ├── channels/        Per-channel markdown policies
├── pkg/           Shared Go libraries    ├── custom-skills/   User SKILL.md runbooks
├── rules/         Base engine invariants ├── services/        Service configs & dashboards
└── .agents/skills/ Built-in agent skills └── k8s/             Flux patches & extra workloads
```

```text
┌──────────────────────────────────────────────────────────────────────────────────────────────────┐
│                                    MULTIPLEXED INGRESS LAYER                                     │
├───────────────────────────────┬─────────────────────────────────┬────────────────────────────────┤
│ Voice & Telephony Ingress     │ HTTP REST & Event Webhooks      │ Discord Gateway Funnel         │
│ • /voice/ask Voice Pipeline   │ • /prompt (Prompt Injection)    │ • Discord Gateway WebSocket    │
│ • Twilio PSTN Voice Calls     │ • /discord/message Outbound     │ • Catch-up Sweeps & JetStream  │
│ • Optional STT/TTS Sidecars   │ • Edge Gateway Webhooks         │ • POST /internal/discord/      │
│ • Low-Latency Audio Routing   │                                 │   message & interaction        │
│                               │                                 │ • Ambient Wake Classification  │
└───────────────────────────────┴─────────────────────────────────┴────────────────────────────────┘
                                                 │
                                                 ▼
┌──────────────────────────────────────────────────────────────────────────────────────────────────┐
│                              AGENT EXECUTION CORE & DURABLE WORKER                               │
│  • Stateless HTTP Ingress Front Door                                                             │
│  • Multi-Engine Restate Worker (Claude Code, Codex, Google Antigravity, Muse Code)               │
│  • Durable Restate sessions (ThreadSession, DispatchSession, TurnRunner, VoiceSession)           │
│  • Autonomous Subagent Orchestrator & SDD Planning Engine                                        │
│  • Self-Healing GitOps Worker (Proactive CI/CD & RoboRev Remediation)                            │
│  • Read-Only Mounts (:ro), Child-Process Secret Scrubbing & Pre-Tool Hook Guardrails             │
│  • Two-Tier Ambient Wake Classifier & PostgreSQL 19 Multi-Turn Thread Memory                     │
└──────────────────────────────────────────────────────────────────────────────────────────────────┘
                                                 │
                                                 ▼
┌──────────────────────────────────────────────────────────────────────────────────────────────────┐
│                    SELF-HOSTED APPLICATION PLATFORM & SOFTWARE FACTORY (k3s)                     │
├───────────────────────────────┬─────────────────────────────────┬────────────────────────────────┤
│ Platform Runtime & Primitives │ Autonomous Software Factory     │ Agent Core & Web Surfaces      │
│ • k3s (1 to N nodes)          │ • Multi-PR Build Orchestrator   │ • Stateless Ingress & Worker   │
│ • lan-gateway & edge-gateway  │ • Restate Build State Machines  │ • Scheduler, Memory & Telephony│
│ • restate (RestateCluster)    │ • JetStream Build Event Bridge  │ • Transcript Search & Indexer  │
│ • nats (NATS JetStream)       │ • Vikunja DAG Backlog & MCP     │ • homepage, console, docs      │
│ • CloudNativePG Postgres 19   │ • GitHub & Discord Event Router │ • agentsview Session HUD       │
│ • infisical, valkey, coredns  │ • GitHub Actions CI Webhooks    │ • headlamp & infisical UIs     │
│ • OpenTelemetry Collector     │ • flux-system GitOps Engine     │ • Optional GPU / Kiosk Nodes   │
│ • Streamable HTTP MCPs        │ • RoboRev Automated Code Review │                                │
└───────────────────────────────┴─────────────────────────────────┴────────────────────────────────┘
                                                 │
                                                 ▼
┌──────────────────────────────────────────────────────────────────────────────────────────────────┐
│                            AUTONOMOUS TOOL RUNTIME (MCP) & TELEMETRY                             │
├───────────────────────────────┬─────────────────────────────────┬────────────────────────────────┤
│ Persistent Scheduler MCP      │ Cognitive Memory MCP            │ VictoriaMetrics TSDB           │
│ Kubernetes MCP                │ Infisical Secrets MCP           │ vmalert Anomaly/Alert Rules    │
│ GitHub Operations MCP         │ Discord REST MCP                │ VictoriaLogs (LogsQL)          │
│ Kernel Browser MCP            │ VictoriaMetrics MCP             │ VictoriaTraces (OTLP)          │
│ Twilio Telephony MCP          │ Multi-PR Build Queue MCP        │ Grafana & Headlamp Dashboards  │
│ Vikunja Issue Tracker MCP     │ VictoriaLogs/Traces MCP         │ Fluent Bit Log DaemonSet       │
└───────────────────────────────┴─────────────────────────────────┴────────────────────────────────┘
```

### Defense-in-Depth Agent Guardrails

- **Read-Only Repository & Credential Mounts (`:ro`)**: Live repositories (`/share/aerial`, `/share/aerial-config`), OAuth credentials, and secret bundles are mounted read-only at the container boundary, forcing all changes through isolated scratch clones (`scripts/aerial-pr.sh init`) and reviewed Pull Requests.
- **Child-Process Secret Scrubbing**: Database passwords, GitHub PATs, Discord tokens, and API keys are stripped from the child process environment before spawning Claude Code, OpenAI Codex, Google Antigravity (`agy`), and Muse Code so the agent acts strictly through typed MCP servers.
- **Compiled Pre-Tool Hook Interceptors**: Go pre-tool hooks inspect every agent tool call before execution to block read-only or live-SSH mutations, scan staged git diffs for leaked secrets or private IPs, prevent foreground polling loops, and bound filesystem and telemetry queries.
- **Outbound & Log Secret Redaction**: Outbound Discord messages and log streams pass through exact and derived-encoding (`base64`, URL, hex, JSON-escaped) secret redaction.

---

## Closed-Loop Software Factory Workflow

Where standalone coding agent orchestrators run in local `tmux` sessions without a deployment target, Aerial runs a self-hosted, lights-out delivery pipeline directly on its Kubernetes platform primitives (**Restate**, **NATS JetStream**, and **PostgreSQL 19**):

```text
┌────────────────────┐    ┌────────────────────┐    ┌────────────────────┐    ┌────────────────────┐    ┌────────────────────┐
│  1. DAG BACKLOG    │    │ 2. PLAN & SCRATCH  │    │ 3. DURABLE BUILD   │    │ 4. CI & REVIEW     │    │  5. PUSH GITOPS    │
│  Issue Tracker +   ├───►│ Ephemeral Clone &  ├───►│  Restate + NATS    ├───►│ GitHub Actions CI  ├───►│  Flux CD Reconcile │
│  Ready Queue & RRF │    │ Multi-Agent Review │    │ Multi-PR DAG Queue │    │ & Code Review Gate │    │  & Live Rollout    │
└────────────────────┘    └────────────────────┘    └────────────────────┘    └─────────┬──────────┘    └────────────────────┘
                                    ▲                                                   │
                                    └────────── Proactive Self-Healing Wake ────────────┘
                                                 (on CI or RoboRev failure)
```

1. **Dependency-Aware DAG Backlog (Vikunja + Issue Tracker MCP)**: Aerial tracks features, multi-stage epics, and deferred discoveries as a directed acyclic graph (DAG) in **Vikunja** backed by PostgreSQL 19 (`pgvector` + full-text hybrid RRF search), exposing an unblocked `ready` queue so the agent retains context across sessions.
2. **Ephemeral Scratch Clones & Multi-Agent Review**: The agent authors code, schema, and manifest changes in isolated scratch clones (`scripts/aerial-pr.sh init <REPO>`), runs parallel multi-agent review panels, and verifies changes locally (`./scripts/verify.sh --staged`) before submitting.
3. **Durable Multi-PR Build Pipelines (Restate + NATS JetStream)**: The agent enqueues multi-PR and cross-repository rollouts (such as shipping an upstream engine feature before enabling downstream config) as a single DAG build via the Multi-PR Build MCP (`create_build`). **Restate** durable Virtual Objects (`Build`, `BuildRouter`) and **NATS JetStream** (`aerial.pr.>`) coordinate ordered chunk execution and GitHub auto-merge (`SQUASH`).
4. **GitHub Actions CI & Automated Code Review**: Pull Requests trigger GitHub Actions CI test and coverage suites, Ariga Atlas declarative SQL schema linting, and automated **RoboRev** code review gates across repositories.
5. **Event-Driven Push GitOps & Self-Healing (Edge Router + Flux CD + Restate)**: Authenticated GitHub push and CI webhooks flow through `edge-gateway` to **the webhook router**, which forwards events to Restate `PRObject` and `RepoObject` on **Restate build state machines**. In turn, **Restate build state machines** update `ConfigMap/aerial-image-tags` in `flux-system`, trigger immediate **Flux CD** Kustomization reconciliation, publish `aerial.pr.>` facts onto **NATS JetStream** to advance dependent build chunks, and, if CI checks fail or **RoboRev** review checks request changes, wake **the execution worker** with the failure context and review findings to remediate the branch.

---

## Why Aerial & How It Compares

Modern developer platforms typically fall into one of three silos: infrastructure orchestration without deployment-capable agents, standalone CLI coding loops without a deployment target, or conversational chat agents running as ephemeral background scripts. Aerial bridges these paradigms into a closed loop:

```text
┌──────────────────────────────┬──────────────────────────────┬──────────────────────────────┐
│  Homelab & Self-Hosted PaaS  │ Autonomous Software Factory  │     Self-Hosted AI Agent     │
│   (Cluster Infrastructure)   │   (Spec-to-Production Loop)  │    (Multimodal Glass Box)    │
└──────────────┬───────────────┴──────────────┬───────────────┴──────────────┬───────────────┘
               │                              │                              │
               └──────────────────────► AERIAL ◄─────────────────────────────┘
                               (Closed-Loop Platform)
```

| Capability | Homelab & Self-Hosted PaaS<br>*(home-ops, khuedoan/homelab, Coolify, Dokploy)* | Software Factories & Agent Control Planes<br>*(LoopForge, SoduWork, Paperclip, Multica, OpenSRE, Gas Town, Beads, Attractor, OpenHands)* | Self-Hosted AI Agents<br>*(Hermes Agent, OpenClaw)* | **Aerial** |
| :--- | :--- | :--- | :--- | :--- |
| **Primary Architecture** | Declarative GitOps, compose manifests, or container app dashboards | Multi-CLI sandboxes, agent task boards, or standalone CI triage runners | Dedicated assistant daemon, chat bot, or long-polling desktop service | **Unified Kubernetes (`k3s`) GitOps platform + durable execution runtime + autonomous agent** |
| **Stateful Orchestration** | Standard Kubernetes controllers or Docker Swarm | In-process runners, Docker sandboxes, or app-level ticket/heartbeat stores | Local process runtime, SQLite storage, or filesystem session state | **Restate RocksDB-backed virtual objects + NATS JetStream durable event streaming** |
| **Delivery & Backlog** | Manual commits or human-driven CI/CD pipelines | Issue graphs (Beads), shared agent boards (Paperclip/Multica), or SOP workflow graphs | Conversational reminders, local cron schedules, or chat task lists | **Integrated Vikunja + PostgreSQL 19 (`pgvector` + FTS hybrid RRF) dependency `ready` queue** |
| **Multi-PR Workflows** | Manual multi-repo PR coordination | Single-PR delivery loops or manual multi-repo rollout coordination | Chat-driven subagent workflows without multi-PR coordination state | **Restate `Build`/`PRObject` state machines coordinating multi-PR DAG builds and auto-squash** |
| **Deployment & Self-Healing** | GitOps sync alerts (human triages build/deploy breaks) | Stops at the PR or point-tool CI triage (OpenSRE); no built-in cluster GitOps target | Standalone assistant without built-in Kubernetes GitOps delivery | **Push GitOps (Flux CD) + automated reactive wake on CI/review failure for instant branch remediation** |
| **Glass-Box Observability** | Cluster Grafana/Prometheus (app-level only) | CLI stdout, terminal webviews, or task trace inspectors | Terminal output, chat logs, or developer UI inspectors | **Operator HUD (`console`), transcript timeline (`agentsview`), Restate UI, Grafana, and VictoriaLogs/Traces** |
| **Memory & Knowledge** | None (infrastructure only) | Repository context, workspace notes, or session history | Vector search, markdown memory files, or dynamic skill synthesis | **PostgreSQL 19 hybrid RRF (`pgvector` + FTS) + memory reinforcement, dreaming consolidation & procedural skill synthesis** |
| **Multi-Modal Interaction** | Web UI dashboards | CLI terminal or local web sandbox UI | Discord/Telegram chat, with available voice/telephony or browser plugins | **Discord Gateway, real-time voice, PSTN phone calls, and headful browser automation** |
| **Security & Guardrails** | Standard Linux/RBAC permissions | Container environment isolation, OS-level sandboxes, or workspace boundaries | Direct host tool execution, permission prompts, or container isolation | **Defense-in-depth: `:ro` repository mounts, child-process secret scrubbing, and pre-tool compiled interceptors** |

---

## Built-In Web Dashboards

Unlike black-box background daemons that hide state inside CLI logs or local files, Aerial pairs every layer of the platform, software factory, and agent with a built-in web dashboard. `lan-gateway` routes core subpath views out of the box (`http://<NODE_IP>/...`), while standalone root-path apps resolve in-cluster via CoreDNS (`*.aerial`) and expose to your LAN via `HTTPRoute` hostnames or `kubectl port-forward`:

| Interface | Route / Service | Purpose |
| :--- | :--- | :--- |
| **Root Service Portal (`homepage`)** | `http://<NODE_IP>/` | Unified landing dashboard with live service health monitors and status widgets |
| **Operator Console (`console`)** | `http://<NODE_IP>/console/` | Real-time mission control HUD for active agent turns, multi-PR DAG builds, schedules, and memory facts |
| **Session & Trace Inspector (`agentsview`)** | `http://<NODE_IP>/agentsview/` | Full multi-turn conversation transcripts, subagent execution trees, and tool call timelines |
| **Living Documentation Portal (`docs`)** | `http://<NODE_IP>/docs/` | Docsify web portal rendering architectural specifications, Mermaid diagrams, and operational runbooks |
| **Restate Durable Execution UI (`restate`)** | `http://<NODE_IP>/restate/` | Built-in Restate admin console for `Build` / `BuildRouter` services, RocksDB virtual object state, and execution journals |
| **Metrics, Logs & Traces (`grafana`, `victorialogs`, `victoriatraces`)** | `http://<NODE_IP>/grafana/` & `Service/victoria*` (`/select/vmui/`) | Anonymous-admin Grafana with pre-provisioned system/Postgres/container/token dashboards, plus LogsQL and OTLP trace `vmui` consoles |
| **DAG Backlog & Issue Board (Vikunja)** | In-cluster Vikunja service | Visual Kanban, list, Gantt, and dependency board for browsing and managing the software factory's task graph |
| **Kubernetes & Flux Explorer (`headlamp`)** | `Service/headlamp` | Read-only Kubernetes dashboard preloaded with `headlamp-plugin-flux` for pods, events, and Flux GitOps rollouts |
| **Secrets Governance UI (`infisical`)** | `Service/infisical` | Web vault for environment secrets, machine identities, and External Secrets Operator sync status |

---

## Customizing Aerial & Documentation

All user customization lives in your private config repository (start from [**`azylman/aerial-config-example`**](https://github.com/azylman/aerial-config-example)):

| Goal | What's Covered | Configuration Path |
| :--- | :--- | :--- |
| **Configure models, channels & persona** | Effort-tiered models, Discord channel wake policies, admin allowlists, and persona rules | [`config.yaml` & `rules/`](https://github.com/azylman/aerial-config-example) |
| **Add custom workflow skills** | On-demand `SKILL.md` runbooks compatible with the `agentskills.io` standard | [`custom-skills/`](https://github.com/azylman/aerial-config-example/tree/main/custom-skills) |
| **Connect custom MCP servers** | Registering internal or remote Streamable HTTP MCP tools and secrets | [`mcp_servers` in `config.yaml`](https://github.com/azylman/aerial-config-example/blob/main/config.yaml) |
| **Intercept or enrich channel turns** | Lifecycle webhooks (`on_wake`, `pre_turn`, `post_turn`) for custom sidecars | [Channel Lifecycle Webhooks](rules/discord/02-channels.md) |
| **Deploy extra apps or scale nodes** | Adding Kubernetes workloads, HA Postgres, TLS, and GPU/kiosk node pinning | [`k8s/` Overlays](https://github.com/azylman/aerial-config-example/tree/main/k8s) |

---

## Contributing, Security & License

- **Contributing**: See [CONTRIBUTING.md](CONTRIBUTING.md) for local setup, testing expectations, and the two-repository separation guidelines.
- **Security**: Report vulnerabilities privately via GitHub Security Advisories as described in [SECURITY.md](SECURITY.md).
- **License**: Licensed under the [Apache License 2.0](LICENSE).
