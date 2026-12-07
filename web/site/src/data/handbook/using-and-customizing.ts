import { type HandbookCategory } from './types';

export const USING_AND_CUSTOMIZING_CATEGORY: HandbookCategory = {
  id: 'using-and-customizing',
  number: 2,
  title: 'Using & Customizing',
  summary:
    'Switch CLI engines, use voice and browser tools, author and evolve skills, and connect custom MCP servers or webhooks.',
  pages: [
    {
      id: 'multi-engine-cli',
      title: 'Multi-Engine CLI & Hot-Swapping',
      summary:
        'Configure and switch between Claude Code, OpenAI Codex, Google Antigravity, and Muse Code without losing thread history.',
      sections: [
        {
          id: 'supported-cli-engines',
          title: 'Supported CLI Engines and Model Tiers',
          lead: 'Aerial runs four coding CLI engines behind one durable execution layer.',
          paragraphs: [
            'The durable execution engine dispatches each turn to one configured CLI runtime. You select the active `engine` and default `model` in `config.yaml`.',
            'Aerial maps channel effort levels to separate model tiers. High-effort channels use the primary `model`, while medium and low tiers use faster models.',
          ],
          bullets: [
            'Set `engine` to `claude` to run Claude Code with Claude models.',
            'Set `engine` to `codex` to run OpenAI Codex with GPT models.',
            'Set `engine` to `agy` to run Google Antigravity with Gemini models.',
            'Set `engine` to `muse` to run Muse Code with Muse models.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'config.yaml engine and model tier settings',
              code: `engine: claude
model: claude-opus-4-6
medium_effort_model: claude-sonnet-4-6
low_effort_model: claude-haiku-4-5

channels:
  default:
    mode: thread
    effort: high`,
            },
          ],
        },
        {
          id: 'hot-swapping-engines',
          title: 'Hot-Swapping Engines Without State Loss',
          lead: 'Change engines in `config.yaml` while active Discord threads keep full context.',
          paragraphs: [
            'The durable execution engine stores conversation history, workspace state, and session records in PostgreSQL. Engine processes stay stateless between turns.',
            'When you update `engine` or `model` in `config.yaml`, the GitOps sync reloads the file automatically. The next turn spawns the new CLI engine with the existing thread transcript.',
          ],
          steps: [
            'Edit `engine` and `model` in your private config repository.',
            'Commit and push the change to trigger GitOps config sync.',
            'Send a follow-up message in any active thread to start the new engine.',
            'Verify the active engine name in the console or execution logs.',
          ],
          checkpoint:
            'The next reply in the Discord thread runs on the new `engine` and `model` while preserving prior thread context.',
          callout: {
            type: 'note',
            title: 'Last Known Good Configuration',
            text: 'If `config.yaml` contains invalid YAML syntax, the runtime keeps the previous valid configuration in memory and posts an alert to `system_channel`.',
          },
        },
        {
          id: 'credential-sources-and-binaries',
          title: 'Credential Sources and Binary Overrides',
          lead: 'Declare explicit credential paths and optional CLI binary locations in `config.yaml`.',
          paragraphs: [
            'Each CLI engine reads its authentication token from a declared credential source. See Infisical Secrets & CLI Auth for Infisical secret names and mount setup.',
            'You can override default CLI binary paths when testing custom builds or pinned releases inside the execution container.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Explicit credential_sources and binary path overrides',
              code: `credential_sources:
  oauth:
    path: /local/antigravity-oauth-token
  codex:
    path: /local/codex-auth.json
  muse:
    disabled: true

claude_bin: /opt/harness/bin/claude
codex_bin: /opt/harness/bin/codex
agy_bin: /opt/harness/bin/agy
muse_bin: /opt/harness/bin/muse`,
            },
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
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'multimodal-io',
      title: 'Scheduling, Voice, Phone & Browser',
      summary:
        'Use persistent schedules, local CUDA speech pipelines, Twilio phone calls, and headless browser automation.',
      sections: [
        {
          id: 'persistent-scheduling',
          title: 'Persistent Schedules, Heartbeats, and Event Watches',
          lead: 'The persistent scheduler survives restarts and delivers prompts through the main harness.',
          paragraphs: [
            'Aerial exposes four scheduling primitives over MCP. The persistent scheduler stores every trigger in PostgreSQL and evaluates schedules in your configured timezone.',
            'Choose the trigger type that matches your notification goal. Avoid silent polling loops inside agent turns.',
          ],
          bullets: [
            'Use `schedule_recurring` for unconditional messages on a 5-field cron schedule.',
            'Use `schedule_once` for one-time delayed reminders at a target time.',
            'Use `schedule_heartbeat` for silent background checks that message Discord only on state changes.',
            'Use `watch_event` for deterministic triggers on Flux deployments, build events, or camera alerts.',
          ],
          callout: {
            type: 'important',
            title: 'Use Persistent Scheduler Tools Only',
            text: 'Never use ephemeral CLI timers or shell sleep loops for user reminders. Ephemeral timers disappear when a daemon rotates or restarts.',
          },
        },
        {
          id: 'local-cuda-voice',
          title: 'Local CUDA Speech Recognition and Synthesis',
          lead: 'Run low-latency voice turns on local GPU inference without third-party speech APIs.',
          paragraphs: [
            'The local speech service runs ONNX Runtime with CUDA acceleration. It performs speech recognition with NeMo Parakeet TDT 0.6B v2 and speech synthesis with Kokoro-82M.',
            'The speech service also verifies speaker identity with ECAPA-TDNN embeddings before routing voice commands to the execution engine.',
          ],
          bullets: [
            'Configure `voice.engine` and `voice.model` in `config.yaml` for fast voice responses.',
            'List permitted voice tools under `voice.allowed_tools` to keep spoken turns focused.',
            'Set `voice.prewarmed_targets` to keep kiosk audio pipelines ready for immediate playback.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Voice pipeline configuration in config.yaml',
              code: `voice:
  engine: agy
  model: gemini-2.5-flash
  prewarmed_targets:
    - kiosk
  allowed_tools:
    - schedule_once
    - list_schedules`,
            },
          ],
        },
        {
          id: 'pstn-phone-calls',
          title: 'Autonomous Twilio Phone Calls',
          lead: 'Place and steer outbound PSTN phone calls through the phone MCP server.',
          paragraphs: [
            'The phone service bridges Twilio voice streams with real-time speech synthesis and transcription. Agents can call businesses, navigate phone menus, and report outcomes back to Discord.',
            'Every call runs as a tracked session. You can inspect call status, steer the live conversation, or end the call from any turn.',
          ],
          steps: [
            'Call `ensure_phone_number` to verify your provisioned outbound Twilio number.',
            'Call `initiate_call` with a target phone number and clear call objective.',
            'Call `get_call_status` or `steer_call` to monitor progress and send live instructions.',
            'Call `end_call` to terminate an active call immediately.',
          ],
        },
        {
          id: 'headless-browser-automation',
          title: 'Headless Browser Automation and Payments',
          lead: 'Automate web tasks with Kernel browser tools, 1Password credentials, and Stripe virtual cards.',
          paragraphs: [
            'The browser MCP server controls an isolated Chromium session through Kernel. Agents navigate pages, capture accessibility snapshots, click elements, type input, and take screenshots.',
            'For authenticated workflows and user-approved purchases, pair browser sessions with scoped 1Password vault lookups and one-time Stripe virtual payment credentials.',
          ],
          steps: [
            'Call `browser_open_tab` (optionally with a target URL) to open an isolated tab and obtain a `tab_id`.',
            'Call `browser_snapshot` with `tab_id` to inspect interactive elements before clicking or typing.',
            'Call `browser_click` and `browser_type` with `tab_id` to complete form fields and navigation steps.',
            'Call `browser_close_tab` with `tab_id` when finished to release the tab.',
            'Stop and ask the user whenever a site displays a CAPTCHA or anti-bot gate.',
          ],
          callout: {
            type: 'warning',
            title: 'Never Bypass Anti-Bot Gates',
            text: 'Aerial must never solve, compute, or bypass CAPTCHAs or human-verification challenges. Stop and notify the user to complete verification directly.',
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
        'Structure progressive-disclosure skills with YAML frontmatter, references, scripts, and config repository overrides.',
      sections: [
        {
          id: 'skill-directory-layout',
          title: 'Skill Directory Layout and Frontmatter',
          lead: 'Place each skill in its own folder with a required `SKILL.md` entry file.',
          paragraphs: [
            'Built-in skills live under `.agents/skills/discord/<SKILL_NAME>/` in the core repository. Each folder contains a `SKILL.md` file with YAML frontmatter.',
            'The frontmatter defines two required fields: `name` and `description`. The runtime exposes only these two fields in the initial prompt so inactive skills consume minimal context.',
          ],
          steps: [
            'Create a lowercase hyphenated directory name that matches the frontmatter `name` field.',
            'Write a concrete `description` that states exact trigger conditions and exclusions.',
            'Keep `SKILL.md` focused on the core procedure and decision rules.',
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
          lead: 'Split large domain knowledge into optional subdirectories that agents load on demand.',
          paragraphs: [
            'Long monolithic runbooks waste context tokens on every turn. Progressive disclosure keeps `SKILL.md` concise and moves deep material into companion folders.',
            'Agents read `SKILL.md` when a task matches its description, then read specific reference files only when the task requires those details.',
          ],
          bullets: [
            'Store detailed schemas, checklists, and API contracts in `references/`.',
            'Store deterministic helper utilities and validation scripts in `scripts/`.',
            'Store static templates or sample payloads in `assets/` or `examples/`.',
            'Link companion files explicitly from `SKILL.md` so agents know when to open them.',
          ],
          codeSnippets: [
            {
              language: 'text',
              caption: 'Standard skill folder layout',
              code: `.agents/skills/discord/release-audit/
├── SKILL.md
├── references/
│   └── checklist.md
└── scripts/
    └── verify-digests.sh`,
            },
          ],
        },
        {
          id: 'private-config-overrides',
          title: 'Private Config Repository Override Precedence',
          lead: 'Place private skills in category subfolders under `custom-skills/` in your config repository.',
          paragraphs: [
            'The core repository must remain generic and free of personal data. Author private runbooks at `custom-skills/<CATEGORY>/<SKILL_NAME>/SKILL.md` using the `common`, `discord`, `voice`, or `ephemeral` category.',
            'The `discord` and `voice` runtimes load `common` plus their own category. The `ephemeral` runtime loads only `custom-skills/ephemeral/` and does not inherit `common`. Private skills shadow built-in skills with the same folder name.',
          ],
          steps: [
            'Place private runbooks at `custom-skills/<CATEGORY>/<SKILL_NAME>/SKILL.md` in your config repository.',
            'Use `common` for skills shared by `discord` and `voice`, or repeat skills under `ephemeral` for dispatch workers.',
            'Keep personal addresses, private URLs, and household rules out of the core repository.',
            'Push changes to your config repository so GitOps syncs the updated skill automatically.',
          ],
          checkpoint:
            'After GitOps sync, the private skill overrides any built-in skill with the same folder name.',
          callout: {
            type: 'tip',
            title: 'Shadowing Built-In Skills',
            text: 'Copy a built-in skill into `custom-skills/<CATEGORY>/<SKILL_NAME>/` with the same name when you need environment-specific steps without forking the core repository.',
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
        'Benchmark, mutate, and promote higher-performing agent skills using Regularized Recursive Self-Improvement.',
      sections: [
        {
          id: 'rrsi-overview',
          title: 'Regularized Recursive Self-Improvement (RRSI) Loop',
          lead: 'Aerial includes a built-in RRSI framework based on Google Research’s RRSI process.',
          paragraphs: [
            'Manual prompt tuning rarely proves whether a skill edit helps across engines. Aerial’s RRSI loop evaluates candidate skill mutations against pluggable benchmark domains before you merge them.',
            'The architecture splits the generic harness in `aerial` (`rrsi/` and `services/rrsi-evaluator/`) from pluggable, skill-grouped domains in `https://github.com/azylman/aerial-rrsi-domains` (`domains/<skill>/<domain>/` with an `rrsi.json` manifest).',
            'Each round coordinates five explicit roles: the Proposer drafts a scoped skill edit, the Critic validates it against domain denylists and diff guards, the Evaluator (`http://rrsi-evaluator.aerial.svc.cluster.local:8080`) spawns isolated trial Jobs injecting `/opt/rrsi/rrsi-trial` into any OCI runner image, the History ledger records outcomes, and the Selector computes the multi-engine Pareto frontier.',
          ],
          steps: [
            'Fix a baseline directory containing control and treatment runs before round 1.',
            'Shallow-clone `aerial-rrsi-domains` locally so `rrsi` can read `critic_denylist` from `rrsi.json`.',
            'Run each evolution round in an isolated action chunk so long matrices never time out.',
            'Inspect the updated Pareto frontier ledger after every completed round.',
          ],
        },
        {
          id: 'benchmark-matrices-and-rounds',
          title: 'Running Multi-Round Benchmark Matrices & Custom Images',
          lead: 'Execute `rrsi run-round` against a domain manifest, a dedicated baseline directory, and operator-authorized OCI runner images.',
          paragraphs: [
            'A domain manifest (`rrsi.json`) under `domains/<skill>/<domain>/` in `aerial-rrsi-domains` defines the task spec, prompt, seed workspace, critic denylist, and deterministic verifier. You can test a candidate skill across multiple CLI engines in one round.',
            'Bring-Your-Own-Image support lets `rrsi-evaluator` run trials on the unified `aerial-rrsi-trial` image (paired with per-engine `aerial-harness-<engine>` OCI `ImageVolume` mounts at `/opt/harness`) or any operator-authorized OCI image by injecting `/usr/local/bin/rrsi-trial` into the runner container at `/opt/rrsi/rrsi-trial` via an init container. Effective image precedence is: per-run override (`-runner-image` / `runner_image`) > `--runner-image-<engine>` > `--runner-image` > `--trial-harness-image`.',
            'Per-run overrides are checked against an operator allowlist and rejected unless the image matches `--trial-harness-image`, `--runner-image`, a `--runner-image-<engine>` flag, or an entry in `--allowed-runner-images`. Point `-baseline-dir` at a dedicated symlink directory containing only fixed baseline runs so subsequent round outputs never pollute baseline comparisons.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Clone domains for local critic checks, run one RRSI round, and inspect the frontier',
              code: `rm -rf /tmp/rrsi-domains && git clone --depth 1 http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/azylman/aerial-rrsi-domains.git /tmp/rrsi-domains

rrsi run-round \\
  -evaluator-url http://rrsi-evaluator.aerial.svc.cluster.local:8080 \\
  -artifacts-dir /data/eval-artifacts \\
  -baseline-dir /data/eval-artifacts/suite-baseline \\
  -ledger /data/eval-artifacts/suite-evolve-ledger.jsonl \\
  -domain system-design-resilience/pulse \\
  -domains-dir /tmp/rrsi-domains \\
  -skill system-design-resilience \\
  -engines claude,agy,codex,muse \\
  -run-prefix suite-r1 \\
  -proposer-cmd "rrsi propose -engine claude -domains-dir /tmp/rrsi-domains -domain system-design-resilience/pulse -repo-url http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/azylman/aerial.git" \\
  -cleanup=true \\
  -timeout 1800

rrsi frontier -ledger /data/eval-artifacts/suite-evolve-ledger.jsonl -engines claude,agy,codex,muse
rrsi summarize -dir /data/eval-artifacts/suite-baseline -format markdown`,
            },
          ],
          checkpoint:
            'The round completes without timeout and `rrsi frontier` prints the updated non-dominated candidates from the JSONL ledger.',
        },
        {
          id: 'pareto-frontier-and-promotion',
          title: 'Pareto Frontier Selection and Promotion',
          lead: 'The Selector promotes only candidates that improve pass rate, latency, or token efficiency without regressions.',
          paragraphs: [
            'The History ledger tracks every candidate’s score, failure modes, and cost metrics. The `rrsi frontier` command computes the non-dominated Pareto frontier across all completed rounds, while `rrsi summarize` formats per-engine pass rates and failure reasons.',
            'Review the diff of the winning candidate branch before opening a pull request. If a round fails mid-sweep, repair the failed round in place without discarding earlier rounds.',
          ],
          steps: [
            'Run `rrsi frontier -ledger <path>` to list all non-dominated skill candidates.',
            'Run `rrsi summarize -dir <run-dir> -format markdown` to inspect per-engine pass rates and failure reasons.',
            'Verify that the winning mutation stays concise and preserves general applicability.',
            'Merge the promoted skill through a standard pull request so CI validates the change.',
          ],
          checkpoint:
            'The promoted skill diff passes CI checks and merges cleanly without regressing baseline pass rates.',
          callout: {
            type: 'note',
            title: 'Chained Action Builds',
            text: 'Dispatch multi-round sweeps as sequential action chunks in the build orchestrator so each round gets a fresh timeout and isolated logs.',
          },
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
      title: 'Custom MCP Servers & Channel Webhooks',
      summary:
        'Register Streamable HTTP MCP servers in config.yaml and implement on_wake, pre_turn, and post_turn webhooks.',
      sections: [
        {
          id: 'registering-mcp-servers',
          title: 'Registering Streamable HTTP MCP Servers',
          lead: 'Connect external tool servers in `config.yaml` using target-scoped categories.',
          paragraphs: [
            'Aerial organizes MCP servers into four target categories: `common`, `discord`, `voice`, and `ephemeral`. The `discord` and `voice` runtimes receive `common` plus their own category, while `ephemeral` receives only `mcp_servers.ephemeral`.',
            'Repeat any shared server that ephemeral dispatch workers need under `mcp_servers.ephemeral`. Use Streamable HTTP endpoints via `server_url` and optional `headers`, or local stdio servers with `command`, `args`, and `env`.',
          ],
          bullets: [
            'Place shared tools like memory, scheduler, or issue trackers under `mcp_servers.common`.',
            'Place engineering or browser tools under `mcp_servers.discord`.',
            'Keep `mcp_servers.voice` minimal to preserve low spoken-turn latency.',
            'Use `mcp_servers.ephemeral` for short-lived background dispatch workers.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Streamable HTTP MCP registration in config.yaml',
              code: `mcp_servers:
  common:
    scheduler:
      server_url: https://scheduler.example.internal/mcp
  discord:
    inventory:
      server_url: https://inventory.example.internal/mcp
      headers:
        Authorization: "Bearer \${INVENTORY_TOKEN}"`,
            },
          ],
        },
        {
          id: 'channel-lifecycle-webhooks',
          title: 'Channel Lifecycle Webhooks Configuration',
          lead: 'Attach HTTP hooks to channel policies to filter ambient wakes, gate turns, or log telemetry.',
          paragraphs: [
            'Each channel policy in `config.yaml` accepts an optional `hooks` block with three stages: `on_wake`, `pre_turn`, and `post_turn`. The `pre_turn` and `post_turn` hooks run on any active channel or thread.',
            'The `on_wake` hook runs only for non-thread Discord messages in `mode: channel` channels, never inside threads or for HTTP client bursts. Aerial sends HTTP POST requests with `Content-Type: application/json` and an `X-Aerial-Event` header, with a default 3000 ms timeout.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Channel hooks block in config.yaml',
              code: `channels:
  "123456789012345678":
    mode: channel
    wake_mode: classifier
    hooks:
      on_wake:
        url: https://sidecar.example.internal/hooks/on-wake
        timeout_ms: 2000
        on_timeout: classify
      pre_turn:
        url: https://sidecar.example.internal/hooks/pre-turn
        timeout_ms: 3000
        on_timeout: drop
      post_turn:
        url: https://sidecar.example.internal/hooks/post-turn
        timeout_ms: 3000`,
            },
          ],
        },
        {
          id: 'webhook-contracts-and-defaults',
          title: 'Exact JSON Contracts and Timeout Defaults',
          lead: 'Return structured JSON decisions from each hook to control routing and context injection.',
          paragraphs: [
            'The `on_wake` hook runs at ingress and returns `override` (`"wake"`, `"drop"`, or `"classify"`) plus an optional `reason`. When `on_wake` times out, the default `on_timeout` action is `classify`.',
            'The `pre_turn` hook gates execution before the CLI starts and can inject prompt context or request a retry. When `pre_turn` times out, the default `on_timeout` action is `drop`.',
            'The `post_turn` hook fires after turn completion with `status`, `duration_ms`, and `token_usage`. It is fire-and-forget and never blocks Discord delivery.',
          ],
          codeSnippets: [
            {
              language: 'json',
              caption: 'on_wake request and response payloads',
              code: `// Request (POST, X-Aerial-Event: on_wake)
{
  "channel_id": "123456789012345678",
  "thread_id": "987654321098765432",
  "message": { "id": "msg-1", "content": "Check deployment status" },
  "timestamp": "2026-12-02T19:00:00Z"
}

// Response
{
  "override": "wake",
  "reason": "matched deployment keyword"
}`,
            },
            {
              language: 'json',
              caption: 'pre_turn request and response payloads',
              code: `// Request (POST, X-Aerial-Event: pre_turn)
{
  "channel_id": "123456789012345678",
  "thread_id": "987654321098765432",
  "burst_count": 1,
  "messages": [],
  "prompt": "Check deployment status",
  "retry_count": 0,
  "timestamp": "2026-12-02T19:00:01Z"
}

// Response
{
  "allow": true,
  "action": "proceed",
  "retry_after_seconds": 0,
  "injected_context": "Active maintenance window ends at 20:00.",
  "metadata": { "ticket_id": "OPS-42" }
}`,
            },
            {
              language: 'json',
              caption: 'post_turn request and response payloads',
              code: `// Request (POST, X-Aerial-Event: post_turn)
{
  "channel_id": "123456789012345678",
  "thread_id": "987654321098765432",
  "status": "success",
  "response_text": "All deployments are healthy.",
  "duration_ms": 4120,
  "token_usage": { "input_tokens": 1200, "output_tokens": 180 },
  "metadata": { "ticket_id": "OPS-42" },
  "timestamp": "2026-12-02T19:00:05Z"
}

// Response
{
  "acknowledged": true,
  "metadata": {}
}`,
            },
          ],
          callout: {
            type: 'tip',
            title: 'Safe Timeout Defaults',
            text: 'Set `on_timeout` to `classify` on `on_wake` and `drop` on `pre_turn` so a slow sidecar never floods a channel with unintended turns.',
          },
        },
      ],
      relatedPages: [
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
