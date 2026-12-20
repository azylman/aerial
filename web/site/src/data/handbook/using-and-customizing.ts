import { type HandbookCategory } from './types';

export const USING_AND_CUSTOMIZING_CATEGORY: HandbookCategory = {
  id: 'using-and-customizing',
  number: 2,
  title: 'Using & Customizing',
  summary:
    'Switch CLI engines, build and deploy your own apps onto your cluster stack, use scheduling, voice, phone, and browser tools, evolve skills, and connect addons or webhooks.',
  pages: [
    {
      id: 'multi-engine-cli',
      title: 'Multi-Engine CLI & Hot-Swapping',
      summary:
        'Switch between Claude Code, OpenAI Codex, Google Antigravity, and Muse Code through the Setup Wizard or Discord without losing thread history.',
      sections: [
        {
          id: 'supported-cli-engines',
          title: 'Supported CLI Engines and Model Tiers',
          lead: 'Aerial runs four coding CLI engines behind one durable execution layer.',
          paragraphs: [
            'The durable execution engine dispatches each turn to your active CLI runtime. Open the Setup Wizard Day-2 Hub (`/setup`) to authenticate and select an engine, or ask Aerial in Discord to update your default model and effort tiers.',
            'Aerial maps channel effort levels (`high`, `medium`, `low`) to separate model tiers so deep engineering channels use flagship models while lightweight channels use faster models.',
          ],
          bullets: [
            '**Claude Code (`claude`)**: runs Anthropic Claude models.',
            '**OpenAI Codex (`codex`)**: runs OpenAI GPT models.',
            '**Google Antigravity (`agy`)**: runs Google Gemini models.',
            '**Muse Code (`muse`)**: runs Muse models.',
          ],
        },
        {
          id: 'hot-swapping-engines',
          title: 'Hot-Swapping Engines Without State Loss',
          lead: 'Switch engines at any time while active Discord threads keep full context.',
          paragraphs: [
            'Conversation history, workspace state, and session records live in PostgreSQL while engine processes stay stateless between turns. Changing engines never resets your ongoing Discord threads.',
            'When you switch engines in the Setup Wizard Day-2 Hub, it commits directly to `main` when unprotected (falling back to a PR only if branch protection blocks direct pushes). If you ask Aerial in Discord, it opens a config PR. Either way, GitOps sync reloads the configuration automatically and the next turn starts on the new engine with the full thread transcript.',
          ],
          steps: [
            'Open the **Engines** card in the Setup Wizard Day-2 Hub (`/setup/`), or ask Aerial in Discord to switch your active engine and model tiers.',
            'Wait for GitOps sync to apply the change (or merge the PR if you used Discord or have branch protection enabled).',
            'Send a follow-up message in any active Discord thread to continue on the new engine.',
            'Confirm the active engine and model in the Operator Console (`/console/`).',
          ],
          checkpoint:
            'The next reply in your Discord thread runs on the new engine and model while preserving prior thread context.',
          callout: {
            type: 'note',
            title: 'Last Known Good Configuration',
            text: 'If a manual `config.yaml` edit introduces invalid YAML syntax, the runtime keeps the previous valid configuration in memory and posts an alert to `system_channel`.',
          },
        },
        {
          id: 'running-multiple-agents',
          title: 'Running Multiple Agents Side-by-Side',
          lead: 'Host sibling agents on separate engines and personas inside one cluster while sharing memory, schedules, and task claims.',
          paragraphs: [
            'You do not have to choose a single model provider for your entire Discord server. One `synapse` gateway can route multiple Discord bot identities (`bots:` in `services/synapse/synapse.yaml`) to dedicated execution workers running different harnesses—such as Claude Code, OpenAI Codex, Google Antigravity, and Muse Code—with distinct personas and channel policies.',
            'Sibling agents share the same durable scheduler, semantic memory store, and dependency-aware task list with atomic task claims so two agents never grab the same backlog item. Each agent runs under its own Kubernetes `ServiceAccount` with scoped RBAC so you can pair a primary admin assistant with narrower specialist or guest bots.',
          ],
          bullets: [
            'Declare additional Discord bot identities under `bots:` in `services/synapse/synapse.yaml`.',
            'Give each agent its own CLI harness, persona rules, and dedicated Kubernetes `ServiceAccount`.',
            'Coordinate shared work across agents through atomic task claims without duplicating effort.',
          ],
        },
        {
          id: 'credential-sources-and-binaries',
          title: 'Engine Credentials and Manual Overrides',
          lead: 'The Setup Wizard stores engine credentials in Infisical and wires `credential_sources` automatically.',
          paragraphs: [
            'When you connect a provider in `/setup`, the wizard writes its OAuth token or API key to Infisical and updates `aerial-config` so External Secrets Operator mounts the credential file and the matching harness `ImageVolume`.',
            'If you maintain `aerial-config` directly or want to pin custom CLI binary paths (`claude_bin`, `codex_bin`, `agy_bin`, `muse_bin`), see the **config.yaml Schema Reference**.',
          ],
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'secrets-and-auth',
          label: 'Infisical Secrets & CLI Auth',
          relation: 'tutorial',
        },
        {
          categoryId: 'architecture',
          pageId: 'ingress-and-sessions',
          label: 'Stateless Ingress & Durable Sessions',
          relation: 'explanation',
        },
        {
          categoryId: 'security',
          pageId: 'hook-guard-rbac',
          label: 'Pre-Tool hook-guard & Admin RBAC',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'building-and-deploying-apps',
      title: 'Building & Deploying Your Own Apps',
      summary:
        'Use Aerial’s continuous CI/CD software factory to author, test, review, and deploy your own services onto your cluster’s Postgres, Restate, NATS, and observability stack.',
      sections: [
        {
          id: 'homelab-app-stack',
          title: 'Running Your Apps on Aerial’s Cluster Stack',
          lead: 'Aerial does not shell out to an external PaaS—every service, sidecar, or custom tool it builds runs directly on your own k3s cluster.',
          paragraphs: [
            'When you ask Aerial to build a new web app, daemon, or custom MCP server, your service shares the same self-hosted infrastructure primitives that power Aerial itself. You get durable storage, workflows, messaging, secrets, routing, and telemetry out of the box without wiring third-party hosting accounts.',
            'Application source code lives in a dedicated repository (or a sidecar repository), while cluster manifests, ingress routes, and secret mappings reconcile from your private `aerial-config` repository through Flux.',
          ],
          bullets: [
            '**Postgres 19 (`pgvector`)**: dedicated app schemas managed through declarative Atlas migrations.',
            '**Restate & NATS JetStream**: crash-safe durable workflows, background queues, and event fan-out.',
            '**Infisical & External Secrets Operator**: scoped runtime credentials synced into Kubernetes Secrets without committing tokens to Git.',
            '**NGINX Gateway Fabric**: clean LAN routes (`lan-gateway`) for dashboards and isolated webhook routes (`edge-gateway`) for external traffic.',
            '**VictoriaMetrics, VictoriaLogs & VictoriaTraces**: built-in metrics, logs, and traces that both you and Aerial can query during debugging.',
          ],
        },
        {
          id: 'continuous-cicd-loop',
          title: 'From Discord Request to Live Rollout',
          lead: 'Every line of code Aerial authors moves through the same continuous CI/CD software factory—from isolated branch to live Flux rollout.',
          paragraphs: [
            'Rather than editing files on a live host or calling a hosted deploy MCP, Aerial runs a closed-loop delivery pipeline across your repositories. Large features split into dependency-ordered pull requests so code, container images, and cluster manifests land in the right order.',
            'If a unit test, linter, or automated `roborev` code review flags a defect, GitHub webhooks wake Aerial with the failure logs so it patches the branch and re-verifies automatically.',
          ],
          steps: [
            'Describe the service, schema, and UI or API behavior you want in a Discord engineering channel.',
            'Aerial plans the build, writes code and tests in an isolated scratch clone, and runs a pre-PR review panel before opening pull requests.',
            'GitHub Actions runs hermetic build and test checks alongside automated `roborev` diff review; if a check fails, Aerial auto-fixes the branch on the webhook wake.',
            'Green checks trigger automatic squash-merge, container image publication, and GitOps reconciliation onto your k3s cluster via Flux.',
          ],
          checkpoint:
            'All pull requests merge green, Flux reconciles the new Deployment and `HTTPRoute`, and your service is live on your LAN gateway with telemetry flowing into Perses and VictoriaLogs.',
        },
        {
          id: 'wiring-cluster-primitives',
          title: 'Wiring Storage, Routing, Secrets, and Telemetry',
          lead: 'Keep every app declarative in `aerial-config` so rollouts, rollbacks, and incident triage stay uniform across your cluster.',
          paragraphs: [
            'Because each service follows the same Kubernetes and observability conventions as Aerial’s core components, Aerial can inspect your app’s pod status, query its logs and traces through MCP, and ship follow-up fixes through the same CI/CD loop.',
          ],
          bullets: [
            'Add a `Deployment`, `Service`, and `HTTPRoute` under `aerial-config/k8s/` to expose a new UI or API on `lan-gateway`.',
            'Declare an `ExternalSecret` referencing `ClusterSecretStore/infisical-cluster` whenever your app needs API keys or database credentials.',
            'Attach a `VMServiceScrape` (and optional `VMRule` alerts) so metrics appear in VictoriaMetrics and Perses immediately after rollout.',
          ],
          callout: {
            type: 'note',
            title: 'Multi-Repo Rollout Ordering',
            text: 'When a feature spans both a service repository and `aerial-config`, Aerial orders the code and image-publish pull request ahead of the manifest pull request so Flux never reconciles an unpublished image tag.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'multi-pr-orchestration',
          label: 'Multi-PR Cross-Repo Orchestration',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'ci-cd-gitops',
          label: 'Declarative Migrations, CI & GitOps Deploy',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'state-and-durability',
          label: 'PostgreSQL 19 & Restate Durable Execution',
          relation: 'explanation',
        },
        {
          categoryId: 'operations',
          pageId: 'observability',
          label: 'Observability (Metrics, Logs & Traces)',
          relation: 'how-to',
        },
      ],
    },
    {
      id: 'multimodal-io',
      title: 'Scheduling, Voice, Phone & Browser',
      summary:
        'Use persistent reminders and event watches, local CUDA speech pipelines, autonomous phone calls, and headless browser automation.',
      sections: [
        {
          id: 'persistent-scheduling',
          title: 'Persistent Schedules, Heartbeats, and Event Watches',
          lead: 'Ask Aerial in Discord for reminders, recurring checks, or event watches that survive restarts.',
          paragraphs: [
            'The persistent scheduler stores every trigger in PostgreSQL and evaluates schedules in your configured timezone. Describe what you want in plain language in Discord and Aerial selects the matching trigger type.',
          ],
          bullets: [
            '**One-time reminders**: ask for a delayed follow-up at a specific time or relative duration (for example, "remind me in two hours").',
            '**Recurring schedules**: ask for regular briefings or digests on a daily, weekly, or custom cadence.',
            '**Silent change checks**: ask Aerial to monitor a condition in the background and message Discord only when state changes.',
            '**Event watches**: ask Aerial to alert you on deterministic cluster or external events such as Flux rollouts, GitHub workflows, or camera episodes.',
          ],
          callout: {
            type: 'note',
            title: 'Survives Restarts and Upgrades',
            text: 'Because schedules and watch cursors live in PostgreSQL rather than in-memory timers, reminders and recurring jobs continue firing cleanly across pod restarts and upgrades.',
          },
        },
        {
          id: 'local-cuda-voice',
          title: 'Local CUDA Speech Recognition and Synthesis',
          lead: 'Run low-latency voice turns on local GPU inference without third-party speech APIs.',
          paragraphs: [
            'The local speech service runs ONNX Runtime with CUDA acceleration. It performs speech recognition with NeMo Parakeet TDT 0.6B v2 and speech synthesis with Kokoro-82M.',
            'Before routing a spoken command to the execution engine, the speech service verifies speaker identity with ECAPA-TDNN embeddings.',
            'Ask Aerial in Discord to tune your voice model, allowed spoken tools, or pre-warmed kiosk audio targets, or inspect the `voice` schema in **config.yaml Schema Reference**.',
          ],
        },
        {
          id: 'pstn-phone-calls',
          title: 'Autonomous Twilio Phone Calls',
          lead: 'Connect Twilio in the Setup Wizard, then ask Aerial in Discord to place and steer live phone calls.',
          paragraphs: [
            'The phone service bridges Twilio voice streams with real-time speech synthesis and transcription. Aerial can call businesses, navigate phone menus, confirm appointments or reservations, and report outcomes back to your Discord thread.',
            'Every call runs as a tracked session. While a call is active, you can ask Aerial in Discord for live status, send steering instructions mid-call, or tell it to hang up immediately.',
          ],
          steps: [
            'Open the **Connected Apps** card in the Setup Wizard Day-2 Hub (`/setup`) and configure your Twilio credentials.',
            'Ask Aerial in Discord to call a number with a clear objective (such as checking store stock or booking a table).',
            'Reply in the Discord thread if you want to check progress, steer the conversation, or end the call early.',
          ],
        },
        {
          id: 'headless-browser-automation',
          title: 'Headless Browser Automation and Payments',
          lead: 'Let Aerial research pages, fill forms, and complete approved checkouts in an isolated Chromium session.',
          paragraphs: [
            'Aerial drives an isolated headless Chromium session through Kernel to inspect pages, navigate interactive web apps, and attach screenshots directly in Discord.',
            'For authenticated flows and user-approved purchases, Aerial pairs browser sessions with scoped 1Password vault lookups and one-time Stripe virtual cards—requiring your explicit approval before any payment or irreversible submission.',
          ],
          callout: {
            type: 'warning',
            title: 'Human Handoff for Anti-Bot Gates',
            text: 'Aerial never solves, computes, or bypasses CAPTCHAs or human-verification challenges. When a site presents an anti-bot gate, Aerial pauses and notifies you in Discord so you can complete verification directly.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'state-and-durability',
          label: 'PostgreSQL 19 & Restate Durable Execution',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
        {
          categoryId: 'security',
          pageId: 'hook-guard-rbac',
          label: 'Pre-Tool hook-guard & Admin RBAC',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'authoring-skills',
      title: 'Authoring SKILL.md Runbooks',
      summary:
        'Teach Aerial repeatable workflows with progressive-disclosure skills and private config repository overrides.',
      sections: [
        {
          id: 'skill-directory-layout',
          title: 'How Skills Work and Directory Layout',
          lead: 'Describe a repeatable workflow in Discord to have Aerial draft a `SKILL.md` PR, or author one directly in your config repo.',
          paragraphs: [
            'Built-in skills live under `.agents/skills/discord/<SKILL_NAME>/` in the core repository, and private skills live under `custom-skills/` in your `aerial-config` repository. Each skill folder contains a `SKILL.md` file with YAML frontmatter.',
            'The frontmatter defines two required fields: `name` and `description`. The runtime exposes only those two fields in the initial prompt so inactive skills consume minimal context.',
          ],
          codeSnippets: [
            {
              language: 'markdown',
              caption: 'Minimal SKILL.md frontmatter and structure',
              code: `---
name: release-audit
description: >-
  Audit release tags, changelog entries, and container image digests
  before publishing a tagged release.
---

# Release Audit Runbook

1. Verify that all required CI checks pass on the target commit.
2. Confirm that image tags match the release manifest.
3. Publish the release summary with clickable repository links.`,
            },
          ],
        },
        {
          id: 'progressive-disclosure',
          title: 'Progressive Disclosure with References and Scripts',
          lead: 'Split large domain knowledge into companion folders that agents load only when needed.',
          paragraphs: [
            'Long monolithic runbooks waste context tokens on every turn. Progressive disclosure keeps `SKILL.md` focused on the core procedure and moves heavy checklists or templates into companion folders.',
            'Aerial reads `SKILL.md` when a request matches its description, then opens linked reference files only when the task requires them.',
          ],
          bullets: [
            'Store detailed schemas, checklists, and API contracts in `references/`.',
            'Store deterministic helper utilities and validation scripts in `scripts/`.',
            'Store static templates or sample payloads in `assets/` or `examples/`.',
            'Link companion files explicitly from `SKILL.md` so agents know when to open them.',
          ],
        },
        {
          id: 'private-config-overrides',
          title: 'Private Config Repository Override Precedence',
          lead: 'Keep household and environment-specific skills in `custom-skills/` inside your private `aerial-config` repository.',
          paragraphs: [
            'The core repository stays generic and free of personal data. Private skills live at `custom-skills/<CATEGORY>/<SKILL_NAME>/SKILL.md` using the `common`, `discord`, `voice`, or `ephemeral` category.',
            'The `discord` and `voice` runtimes load `common` plus their own category, while `ephemeral` loads only `custom-skills/ephemeral/`. Private skills shadow built-in skills with the same folder name automatically after GitOps sync.',
          ],
          callout: {
            type: 'tip',
            title: 'Shadowing Built-In Skills',
            text: 'Ask Aerial to copy a built-in skill into `custom-skills/<CATEGORY>/<SKILL_NAME>/` when you want environment-specific steps without forking the core repository.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'using-and-customizing',
          pageId: 'rrsi-skill-evolution',
          label: 'Evolving Skills with RRSI',
          relation: 'how-to',
        },
        {
          categoryId: 'architecture',
          pageId: 'two-repo-gitops',
          label: 'Two-Repo GitOps Philosophy',
          relation: 'explanation',
        },
        {
          categoryId: 'security',
          pageId: 'read-only-workspaces',
          label: 'Read-Only Mounts & Scratch Workspaces',
          relation: 'explanation',
        },
      ],
    },
    {
      id: 'rrsi-skill-evolution',
      title: 'Regularized Recursive Self-Improvement (RRSI)',
      summary:
        'Benchmark, mutate, and promote higher-performing agent skills across engines using Regularized Recursive Self-Improvement.',
      sections: [
        {
          id: 'rrsi-overview',
          title: 'Regularized Recursive Self-Improvement (RRSI) Loop',
          lead: 'Aerial includes a built-in RRSI framework that benchmarks candidate skill edits across engines before you merge them.',
          paragraphs: [
            'Manual prompt tuning rarely proves whether a skill edit helps across Claude, Codex, Antigravity, and Muse. Aerial’s RRSI loop runs isolated benchmark trials and promotes only candidates that improve results without regressions.',
            'The generic harness lives in `aerial` (`rrsi/` and `services/rrsi-evaluator/`), while pluggable skill benchmark domains live in `aerial-rrsi-domains` (`domains/<skill>/<domain>/` with an `rrsi.json` manifest).',
            'Each round coordinates five roles: the **Proposer** drafts a scoped skill edit, the **Critic** checks denylists and diff guards, the **Evaluator** runs isolated Kubernetes trial Jobs, the **History** ledger records outcomes, and the **Selector** computes the multi-engine Pareto frontier.',
          ],
        },
        {
          id: 'benchmark-matrices-and-rounds',
          title: 'Running Multi-Round Sweeps',
          lead: 'Ask Aerial in Discord to run an RRSI sweep for a skill and domain—the build orchestrator handles multi-round execution automatically.',
          paragraphs: [
            'Each benchmark domain defines a task spec, seed workspace, critic denylist, and deterministic verifier. When you ask Aerial in Discord to evolve a skill (for example, "run a 3-round RRSI sweep on `writing-go` across all four engines"), Aerial dispatches each round as an isolated action chunk so long matrices never time out.',
            'Trials run on the unified `aerial-rrsi-trial` image paired with per-engine harness `ImageVolume` mounts, or on any operator-allowlisted OCI runner image via Bring-Your-Own-Image injection.',
          ],
          steps: [
            'Ask Aerial in Discord which skill, benchmark domain, and engines you want to evaluate.',
            'Aerial captures a fixed baseline, runs sequential evolution rounds as chained action chunks, and records every trial in a JSONL ledger.',
            'Inspect the per-engine pass rates, failure summaries, and candidate diffs Aerial posts back to the thread.',
          ],
          checkpoint:
            'Each round finishes cleanly and Aerial posts the updated multi-engine Pareto frontier comparison to Discord.',
          callout: {
            type: 'note',
            title: 'Raw CLI Flags & Evaluator Controls',
            text: 'For direct `rrsi run-round`, `rrsi frontier`, and `rrsi summarize` invocations and runner-image precedence rules, see **Built-in Tools, MCPs & CLI Reference**.',
          },
        },
        {
          id: 'pareto-frontier-and-promotion',
          title: 'Pareto Frontier Selection and Promotion',
          lead: 'Promote only candidates that improve pass rate, latency, or token efficiency without regressions.',
          paragraphs: [
            'The Selector identifies non-dominated candidates across all completed rounds so you can compare accuracy, latency, and token cost side by side.',
            'When a winning mutation looks clean and general, approve Aerial to open a pull request so standard CI validates the skill update before merge. If a round fails mid-sweep, Aerial repairs that round in place without discarding earlier progress.',
          ],
        },
      ],
      relatedPages: [
        {
          categoryId: 'using-and-customizing',
          pageId: 'authoring-skills',
          label: 'Authoring SKILL.md Runbooks',
          relation: 'how-to',
        },
        {
          categoryId: 'architecture',
          pageId: 'multi-pr-orchestration',
          label: 'Multi-PR Cross-Repo Orchestration',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'mcp-and-webhooks',
      title: 'Connected Apps, Custom MCPs & Webhooks',
      summary:
        'Connect built-in apps through the Setup Wizard, register custom MCP servers, and attach channel lifecycle webhooks.',
      sections: [
        {
          id: 'registering-mcp-servers',
          title: 'Connected Apps and Custom MCP Servers',
          lead: 'Enable built-in integrations in the Setup Wizard Day-2 Hub, or ask Aerial in Discord to wire any custom MCP server.',
          paragraphs: [
            'For built-in integrations—Google Workspace, Home Assistant, Bluesky, X, Twilio Phone, and Cloudflare—open the **Connected Apps** card in `/setup`. The wizard stores credentials in Infisical and activates the matching MCP server automatically.',
            'For third-party or self-hosted MCP servers, ask Aerial in Discord to register the Streamable HTTP endpoint (or stdio command) in `aerial-config/config.yaml`. Aerial organizes MCP servers into four target scopes so each runtime receives only the tools it needs:',
          ],
          bullets: [
            '**`common`**: shared tools (such as memory, scheduler, or issue trackers) attached to Discord and voice runtimes.',
            '**`discord`**: engineering, browser, and interactive tools attached only to Discord turns.',
            '**`voice`**: minimal toolset kept lean for low spoken-turn latency.',
            '**`ephemeral`**: explicit toolset for background dispatch workers (does not inherit `common`).',
          ],
        },
        {
          id: 'channel-lifecycle-webhooks',
          title: 'Channel Lifecycle Webhooks',
          lead: 'Attach optional HTTP hooks to a Discord channel policy to filter ambient wakes, gate turns, or emit telemetry.',
          paragraphs: [
            'When you need deterministic channel routing or external sidecar integration, each channel policy in `config.yaml` supports three webhook stages: `on_wake`, `pre_turn`, and `post_turn`.',
            'Ask Aerial in Discord to wire a webhook endpoint for a channel, or configure `channels.<NAME>.hooks` directly using the **config.yaml Schema Reference**.',
          ],
          bullets: [
            '**`on_wake`**: runs at ingress for non-thread messages in `mode: channel` channels to return `wake`, `drop`, or `classify` before the ambient classifier runs.',
            '**`pre_turn`**: gates execution before the CLI starts and can allow, drop, retry, or inject dynamic prompt context.',
            '**`post_turn`**: fires asynchronously after turn completion with status, duration, and token usage—never blocking Discord delivery.',
          ],
        },
        {
          id: 'webhook-contracts-and-defaults',
          title: 'Timeout Safeguards and JSON Contracts',
          lead: 'Safe timeout defaults ensure a slow external sidecar never floods a channel with unintended turns.',
          paragraphs: [
            'Aerial sends HTTP `POST` requests with `Content-Type: application/json`, an `X-Aerial-Event` header, and a default `3000` ms timeout.',
            'By default, `on_wake` falls back to `classify` on timeout, `pre_turn` falls back to `drop`, and `post_turn` is fire-and-forget. See **config.yaml Schema Reference** for the exact `config.yaml` block and JSON request/response payload contracts.',
          ],
          callout: {
            type: 'tip',
            title: 'Safe Timeout Defaults',
            text: 'Keep `on_timeout` set to `classify` on `on_wake` and `drop` on `pre_turn` so a slow sidecar never triggers unintended turns.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'security',
          pageId: 'hook-guard-rbac',
          label: 'Pre-Tool hook-guard & Admin RBAC',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
        {
          categoryId: 'security',
          pageId: 'hook-guard-rbac',
          label: 'Pre-Tool hook-guard & Admin RBAC',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'ingress-and-sessions',
          label: 'Stateless Ingress & Durable Sessions',
          relation: 'explanation',
        },
      ],
    },
  ],
};
