import { type HandbookCategory } from './types';

export const REFERENCE_CATEGORY: HandbookCategory = {
  id: 'reference',
  number: 6,
  title: 'Reference',
  summary:
    'Complete reference for built-in agent tools, standard MCP capabilities, repository helper scripts, and the config.yaml schema.',
  pages: [
    {
      id: 'tools-cli-reference',
      title: 'Built-in Tools, MCPs & CLI Reference',
      summary:
        'Complete reference for built-in agent tools, standard MCP capabilities, and repository helper scripts.',
      sections: [
        {
          id: 'repository-helper-scripts',
          title: 'Repository Helper Scripts',
          lead: 'Use these scripts in `scripts/` to install Aerial on desktop or server hosts, submit pull requests, verify changes, and generate database migrations.',
          paragraphs: [
            'The `quickstart.sh`, `verify.sh`, and `atlas-diff.sh` scripts print usage instructions when you pass `--help`. The desktop installers (`install.sh`, `install-macos.sh`, `install-linux.sh`, and `install-windows.ps1`) accept optional version overrides instead of `--help`. The `aerial-pr.sh` script prints its usage line when you run it with no command.',
            'Run `./scripts/aerial-pr.sh` to clone an isolated scratch workspace, verify staged changes, and open a pull request without writing tokens to disk.',
          ],
          tables: [
            {
              headers: ['Command / Tool', 'Purpose', 'Key Flags'],
              rows: [
                [
                  '`./scripts/install.sh`',
                  'Detect macOS or Linux and dispatch to `install-macos.sh` or `install-linux.sh` from `AERIAL_INSTALL_BASE_URL` (default `https://aerial.zylman.com`). Prints the Windows PowerShell command on other OSes.',
                  '`--version <TAG>`',
                ],
                [
                  '`./scripts/install-macos.sh`',
                  'Download and verify `Aerial.app` (with bundled Lima), install to `/Applications`, ad-hoc sign, and launch Aerial on macOS 13.5+.',
                  '`--version <TAG>`',
                ],
                [
                  '`./scripts/install-windows.ps1`',
                  'Verify Store WSL2 and x64 Windows, download and verify `Aerial.exe`, install to `%LOCALAPPDATA%\\Programs\\Aerial`, add a Start Menu shortcut, and launch Aerial.',
                  '`$env:AERIAL_VERSION`',
                ],
                [
                  '`./scripts/install-linux.sh`',
                  'Verify `/dev/kvm`, QEMU, and SSH, download and verify the headless `aerial` CLI + bundled Lima, and symlink `~/.local/bin/aerial`.',
                  '`--version <TAG>`',
                ],
                [
                  '`./scripts/quickstart.sh`',
                  'Install single-node k3s (>= 1.35) and Flux CLI if missing, install Flux controllers, and deploy the Setup Wizard on a Linux server.',
                  '`--help`',
                ],
                [
                  '`./scripts/aerial-pr.sh init`',
                  'Create an isolated scratch clone on a new feature branch.',
                  '`<REPO>`',
                ],
                [
                  '`./scripts/aerial-pr.sh submit`',
                  'Verify staged files, commit, push, and open a pull request.',
                  '`<SCRATCH_DIR> "<TITLE>"`, `--body-file`',
                ],
                [
                  '`./scripts/aerial-pr.sh override-roborev`',
                  'Record a technical override comment and rerun failed review jobs.',
                  '`<PR_NUMBER> "<REBUTTAL>"`',
                ],
                [
                  '`./scripts/verify.sh`',
                  'Format staged Go files, check Bazel files, run linters, and enforce coverage.',
                  '`--staged` (builds docs bundle only when `web/site/` or `web/theme/` changes); omit `--staged` to always build the docs bundle',
                ],
                [
                  '`./scripts/atlas-diff.sh`',
                  'Diff declarative `schema.sql` changes against a temporary PostgreSQL 19 instance and validate migrations.',
                  '`<MIGRATION_NAME> [TARGET_DIR]`',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Initialize a scratch workspace, edit files, and submit a pull request',
              code: `SCRATCH_DIR=$(./scripts/aerial-pr.sh init aerial | jq -r .scratch_dir)
# Edit files inside "$SCRATCH_DIR"
printf '## Summary\nUpdate the reference docs page.\n' > /tmp/pr-body.md
./scripts/aerial-pr.sh submit "$SCRATCH_DIR" "docs(site): update reference page" --body-file /tmp/pr-body.md`,
            },
            {
              language: 'bash',
              caption: 'Generate and validate a declarative PostgreSQL migration',
              code: `./scripts/atlas-diff.sh add_audit_index`,
            },
          ],
          callout: {
            type: 'important',
            title: 'Mandatory PR Descriptions',
            text: 'Provide a `PR_DESCRIPTION.md` file in the scratch root or pass `--body-file` to `./scripts/aerial-pr.sh submit`. The script rejects submissions with empty descriptions.',
          },
        },
        {
          id: 'built-in-mcp-servers',
          title: 'Built-in Agent MCP Servers',
          lead: 'Aerial connects the durable execution engine to modular Model Context Protocol (MCP) servers over Streamable HTTP.',
          paragraphs: [
            'Each MCP server exposes focused, schema-validated tools so agents inspect infrastructure, manage code, and coordinate workflows safely.',
            'Configure optional third-party MCP servers in `config.yaml` while core platform MCP servers stay wired by default.',
          ],
          tables: [
            {
              headers: ['MCP Server', 'Primary Capabilities'],
              rows: [
                [
                  'Kubernetes MCP',
                  'List pods, inspect cluster events, read container logs, and check node resource usage.',
                ],
                [
                  'GitHub MCP',
                  'Read repository files, inspect commits, list pull requests, and post issue or review comments.',
                ],
                [
                  'Discord MCP',
                  'List servers, inspect forum posts, and manage channel messages.',
                ],
                [
                  'Infisical MCP',
                  'List projects, read secret paths, create secrets, and rotate credentials.',
                ],
                [
                  'Shared Task Graph MCP',
                  'Create, claim, link, search, and close backlog tasks across a dependency graph.',
                ],
                [
                  'Telemetry MCPs',
                  'Query metrics from VictoriaMetrics, search structured logs in VictoriaLogs, and inspect spans in VictoriaTraces.',
                ],
                [
                  'Headless Browser MCP',
                  'Navigate web pages, capture screenshots, inspect snapshots, and interact with browser elements.',
                ],
                [
                  'Persistent Scheduler MCP',
                  'Create one-time reminders, recurring schedules, background heartbeats, and deterministic event watches.',
                ],
                [
                  'Semantic Memory MCP',
                  'Store durable household or engineering facts and retrieve relevant context with vector search.',
                ],
                [
                  'Multi-PR Build Orchestrator MCP',
                  'Create, inspect, append, retry, and cancel ordered multi-repository build pipelines.',
                ],
              ],
            },
          ],
        },
        {
          id: 'bazel-build-and-test-targets',
          title: 'Bazel Build and Test Targets',
          lead: 'Bazel builds and tests Go services, shared packages, and the `web/site/` documentation application with hermetic caching.',
          paragraphs: [
            'Run targeted Bazel commands during local iteration, then run `./scripts/verify.sh --staged` before you submit a pull request.',
            'The `web/site/` targets run TypeScript type checking, Vitest unit tests with coverage enforcement, and the Vite production bundle.',
          ],
          tables: [
            {
              headers: ['Command / Target', 'Purpose', 'Key Flags'],
              rows: [
                [
                  '`bazel test //...`',
                  'Execute all Go and web test targets across the monorepo.',
                  'None',
                ],
                [
                  '`bazel test //...` (lint)',
                  'Execute Go static analysis and lint targets.',
                  '`--test_tag_filters=go-lint`',
                ],
                [
                  '`bazel coverage //...`',
                  'Collect code coverage data for the coverage gate.',
                  '`--test_tag_filters="-go-lint"`',
                ],
                [
                  '`bazel test //web/site:typecheck_test //web/site:site_test`',
                  'Verify TypeScript types and Vitest coverage for `web/site/`.',
                  'None',
                ],
                [
                  '`bazel build //web/site:dist`',
                  'Compile the static `web/site/` production bundle.',
                  'None',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Verify the documentation site with Bazel',
              code: `bazel test //web/site:typecheck_test //web/site:site_test
bazel build //web/site:dist`,
            },
          ],
        },
        {
          id: 'configuration-and-environment-variables',
          title: 'Configuration and Environment Variables',
          lead: 'Aerial separates declarative YAML configuration from secret environment variables to prevent credential leaks.',
          paragraphs: [
            'Store all non-secret settings in `config.yaml` and `services/**/*.yaml` inside your private config repository. Never add ad-hoc environment variables for operational flags.',
            'Store all API tokens, bot credentials, and database passwords in Infisical. External Secrets Operator syncs those secrets into scoped per-service Kubernetes Secrets.',
            '`./scripts/quickstart.sh` targets Linux (`x86_64`/`amd64` or `aarch64`/`arm64`) with `k3s >= 1.35` (required for `ImageVolume`), writes AppArmor (`99-apparmor-unconfined.conf`) and inotify (`99-aerial-inotify.conf`) sysctls plus containerd (`10-discard-unpacked.toml`) and kubelet (`10-parallel-pulls.conf`) drop-ins, and creates `/var/lib/aerial/{brain-data,ci-cache,codex-auth}` owned by `1000:1000`.',
          ],
          tables: [
            {
              headers: ['Setting / Variable', 'Scope', 'Description'],
              rows: [
                [
                  '`KUBECONFIG`, `AERIAL_BOOTSTRAP_MANIFESTS`, `AERIAL_WAIT_TIMEOUT`',
                  'Optional quickstart env vars',
                  'Customize kubeconfig path, Setup Wizard manifest source, and rollout timeout.',
                ],
                [
                  '`AERIAL_DATA_DIR`, `AERIAL_SYSCTL_DIR`, `AERIAL_K3S_AGENT_DIR`',
                  'Optional quickstart path overrides',
                  'Override `/var/lib/aerial`, `/etc/sysctl.d`, and `/var/lib/rancher/k3s/agent` directories used by `quickstart.sh`.',
                ],
                [
                  '`ATLAS_DEV_URL`',
                  'Migration env var',
                  'Point `./scripts/atlas-diff.sh` at an existing PostgreSQL 19 dev database instead of a temporary instance.',
                ],
                [
                  '`config.yaml`',
                  'Private config repository',
                  'Update model selection, timezone, channel wake modes, and MCP registrations.',
                ],
              ],
            },
          ],
          callout: {
            type: 'warning',
            title: 'Zero Plaintext Tokens on Disk',
            text: 'Never write `GITHUB_PAT` or other credentials into `.git/config`, YAML manifests, or source files. Pass Git credentials through ephemeral in-memory authentication only.',
          },
        },
        {
          id: 'rrsi-cli-reference',
          title: 'RRSI Skill Evolution CLI Reference',
          lead: 'Execute `rrsi run-round`, `rrsi frontier`, and `rrsi summarize` directly from an execution worker pod or action chunk.',
          paragraphs: [
            'Bring-Your-Own-Image support lets `rrsi-evaluator` run trials on the unified `aerial-rrsi-trial` image (paired with per-engine `aerial-harness-<engine>` OCI `ImageVolume` mounts at `/opt/harness`) or any operator-authorized OCI image by injecting `/usr/local/bin/rrsi-trial` at `/opt/rrsi/rrsi-trial` via an init container. Effective image precedence is: per-run override (`-runner-image` / `runner_image`) > `--runner-image-<engine>` > `--runner-image` > `--trial-harness-image`.',
            'Per-run overrides are validated against the operator allowlist (`--trial-harness-image`, `--runner-image`, `--runner-image-<engine>`, or `--allowed-runner-images`). Point `-baseline-dir` at a dedicated symlink directory containing only fixed baseline runs so round outputs never pollute baseline comparisons.',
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
          categoryId: 'getting-started',
          pageId: 'configuration',
          label: 'Declarative Configuration & LKGC',
          relation: 'tutorial',
        },
        {
          categoryId: 'security',
          pageId: 'read-only-workspaces',
          label: 'Read-Only Workspaces & Scratch Clones',
          relation: 'how-to',
        },
        {
          categoryId: 'operations',
          pageId: 'upgrades-backups-lkgc',
          label: 'Upgrades, Backups & LKGC Fallback',
          relation: 'how-to',
        },
      ],
    },
    {
      id: 'config-yaml-reference',
      title: 'config.yaml Schema Reference',
      summary:
        'Field-by-field reference for top-level runtime settings, channel policies, lifecycle hooks, ambient context, and MCP server registrations in `config.yaml`.',
      sections: [
        {
          id: 'top-level-runtime-and-engine',
          title: 'Top-Level Runtime, Model, and Engine Settings',
          lead: 'Top-level keys in `config.yaml` control the default model, timezone, admin access, CLI execution engine, and worker limits.',
          paragraphs: [
            'Place `config.yaml` at the root of your private configuration repository. The runtime reloads valid changes automatically and keeps the Last Known Good Configuration (LKGC) if parsing or validation fails.',
            'Environment variables override matching scalar fields at startup, while non-secret operational settings belong in `config.yaml`.',
          ],
          tables: [
            {
              headers: ['Key', 'Type', 'Default', 'Description'],
              rows: [
                ['`model`', 'string', '`gemini-3.6-flash-low`', 'Primary LLM model identifier.'],
                [
                  '`low_effort_model`',
                  'string',
                  '`gemini-3.8-flash-low`',
                  'Model used for channels set to `effort: low`.',
                ],
                [
                  '`medium_effort_model`',
                  'string',
                  '`gemini-3.8-flash-medium`',
                  'Model used for channels set to `effort: medium`.',
                ],
                [
                  '`timezone`',
                  'string',
                  '`America/Los_Angeles`',
                  'IANA timezone used to localize user-facing timestamps and schedules.',
                ],
                [
                  '`system_channel`',
                  'string',
                  '`aerial-dev`',
                  'Discord channel name or ID that receives system alerts and config parse diagnostics.',
                ],
                [
                  '`admin_users`',
                  'list of strings',
                  '`[]`',
                  'Discord user IDs or handles granted admin privileges. Matching is case-insensitive and ignores a leading `@`.',
                ],
                [
                  '`engine`',
                  'string',
                  '`agy`',
                  'Process-wide CLI execution engine (`agy`, `claude`, `codex`, `muse`).',
                ],
                [
                  '`agy_bin`, `claude_bin`, `codex_bin`, `muse_bin`',
                  'strings',
                  '`agy`, `claude`, `codex`, `muse`',
                  'Binary names or paths for each CLI engine.',
                ],
                [
                  '`credential_sources`',
                  'object',
                  'None',
                  'Explicit credential inputs for `oauth`, `codex`, and optional `muse`. Each entry specifies either `path` (non-blank file path) or `disabled: true`.',
                ],
                [
                  '`turn_timeout_minutes`',
                  'integer',
                  '`0` (resolves to `120`)',
                  'Per-attempt turn duration cap in minutes. Maximum allowed value is `240`.',
                ],
                [
                  '`classifier_protocol`',
                  'string',
                  'None',
                  'Ambient triage classifier protocol (`systemone` or `ollama`). When set to `systemone`, `classifier_url` is required.',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Top-level runtime, model, engine, and voice configuration',
              code: `model: gemini-3.6-flash-low
low_effort_model: gemini-3.8-flash-low
medium_effort_model: gemini-3.8-flash-medium
timezone: America/Los_Angeles
system_channel: aerial-dev
engine: agy
turn_timeout_minutes: 120
admin_users:
  - "123456789012345678"

credential_sources:
  oauth:
    path: /local/antigravity-oauth-token
  codex:
    disabled: true
  muse:
    disabled: true

voice:
  engine: agy
  model: gemini-2.5-flash
  prewarmed_targets:
    - kiosk
  allowed_tools:
    - schedule_once
    - list_schedules`,
            },
          ],
          callout: {
            type: 'note',
            title: 'LKGC Validation Safeguard',
            text: 'If a commit introduces an invalid `turn_timeout_minutes` value, an unsupported `classifier_protocol`, or malformed YAML, the runtime rejects the reload, keeps the previous valid snapshot in memory, and posts an alert to `system_channel`.',
          },
        },
        {
          id: 'channel-policies',
          title: 'Channel Policies (channels.<NAME>)',
          lead: 'The `channels` map defines per-channel interaction modes, effort tiers, wake behavior, and bot filtering.',
          paragraphs: [
            'Define a `channels.default` entry in every `config.yaml` file. Config validation fails if `channels.default` is missing.',
            'Override policies for specific channels by Discord channel ID or normalized channel name (lowercased, without a leading `#`). Any field omitted on a specific channel inherits its value from `channels.default`.',
          ],
          tables: [
            {
              headers: ['Key', 'Type', 'Default', 'Description'],
              rows: [
                [
                  '`mode`',
                  'string',
                  'Required on `channels.default`',
                  'Channel interaction mode. Canonical values: `threads`, `channel`, `ignore`, `disabled` (also accepts `thread`, `classifier`, `mention`). Specific channels may omit `mode` to inherit from `channels.default`.',
                ],
                [
                  '`effort`',
                  'string',
                  '`high`',
                  'Reasoning effort tier for the channel (`low`, `medium`, `high`).',
                ],
                [
                  '`wake_mode`',
                  'string',
                  'Derived from `mode`',
                  'Controls when the assistant wakes: `mention` (aliases: `mentions`, `direct`), `classifier` (alias: `ambient`), or `all` (alias: `always`). When omitted, `threads` -> `all`, `channel`/`classifier` -> `classifier`, `mention` -> `mention`, `ignore`/`disabled` -> `ignore`.',
                ],
                [
                  '`ignore_bots`',
                  'boolean',
                  '`false`',
                  'Ignores messages authored by bots when `true`. Omitting `ignore_bots` from a configured `channels.default` leaves bots allowed (`false`).',
                ],
                [
                  '`ambient_wake_threshold`',
                  'float',
                  '`0.50` (`channel`/`classifier`) or `0.0`',
                  'Classifier confidence threshold between `0.0` and `1.0`.',
                ],
                [
                  '`no_progress_cards`',
                  'boolean',
                  '`false`',
                  'Disables live Discord progress checklist cards in the channel when `true`.',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Default and per-channel policy overrides',
              code: `channels:
  default:
    mode: threads
    effort: high
    ignore_bots: true
  general:
    mode: channel
    wake_mode: classifier
    ambient_wake_threshold: 0.65
  announcements:
    mode: ignore`,
            },
          ],
          callout: {
            type: 'important',
            title: 'Required Default Channel Entry',
            text: 'Always include `channels.default` with a valid `mode`. Config validation rejects any `config.yaml` that omits `channels.default` or sets `ambient_wake_threshold` outside `0.0` to `1.0`.',
          },
        },
        {
          id: 'channel-hooks-and-ambient-context',
          title: 'Channel Lifecycle Hooks and Ambient Context',
          lead: 'Each channel policy supports optional HTTP lifecycle webhooks under `hooks` and pre-turn tool enrichment under `ambient_context`.',
          paragraphs: [
            'Both `hooks` and `ambient_context` inherit from `channels.default` when left unset on a specific channel policy. Each hook endpoint requires a valid `http` or `https` URL.',
            'Use `ambient_context` to run read-only MCP tools before a turn and inject the rendered template output into the prompt context.',
          ],
          tables: [
            {
              caption: 'Lifecycle webhook hooks (`hooks`)',
              headers: ['Key', 'Type', 'Default', 'Description'],
              rows: [
                [
                  '`hooks.on_wake`',
                  'WebhookEndpoint',
                  'None',
                  'Runs before wake classification to override `wake`, `drop`, or `classify` decisions.',
                ],
                [
                  '`hooks.pre_turn`',
                  'WebhookEndpoint',
                  'None',
                  'Runs before turn execution to `allow`, `retry`, or `drop` a turn and optionally inject context.',
                ],
                [
                  '`hooks.post_turn`',
                  'WebhookEndpoint',
                  'None',
                  'Runs after turn completion for fire-and-forget telemetry or auditing.',
                ],
              ],
            },
            {
              caption: 'WebhookEndpoint fields (`hooks.<HOOK>.*`)',
              headers: ['Field', 'Type', 'Default', 'Description'],
              rows: [
                [
                  '`url`',
                  'string',
                  'Required',
                  'Endpoint `http` or `https` URL for the webhook target.',
                ],
                [
                  '`timeout_ms`',
                  'integer',
                  '`3000` (when unset or `<= 0`)',
                  'Non-negative request timeout in milliseconds.',
                ],
                [
                  '`on_timeout`',
                  'string',
                  '`classify` (`hooks.on_wake`), `drop` (`hooks.pre_turn`); unused on `hooks.post_turn` (fire-and-forget)',
                  'Timeout fallback behavior (`proceed`, `drop`, `retry`, `classify`, or `wake`).',
                ],
              ],
            },
            {
              caption: 'Pre-turn enrichment fields (`ambient_context`)',
              headers: ['Key', 'Type', 'Description'],
              rows: [
                [
                  '`ambient_context.cache_ttl`',
                  'duration string',
                  'Cache lifetime for fetched ambient context results.',
                ],
                [
                  '`ambient_context.timeout_ms`',
                  'integer',
                  'Timeout in milliseconds for ambient context tool calls.',
                ],
                [
                  '`ambient_context.template`',
                  'string',
                  'Inline template string used to format tool results.',
                ],
                [
                  '`ambient_context.tools`',
                  'list',
                  'Tool calls to run, each with `name`, optional `server`, `tool`, and optional `arguments` map.',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Channel lifecycle webhooks and ambient context configuration',
              code: `channels:
  ops-alerts:
    mode: channel
    wake_mode: mention
    hooks:
      pre_turn:
        url: https://hooks.internal.example/pre-turn
        timeout_ms: 2500
        on_timeout: drop
      post_turn:
        url: https://hooks.internal.example/post-turn
    ambient_context:
      cache_ttl: 60s
      timeout_ms: 2000
      template: "Cluster summary: {{.cluster_health}}"
      tools:
        - name: cluster_health
          server: kubernetes
          tool: pods_list
          arguments:
            namespace: default`,
            },
            {
              language: 'json',
              caption: 'on_wake request and response payloads (POST, X-Aerial-Event: on_wake)',
              code: `// Request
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
              caption: 'pre_turn request and response payloads (POST, X-Aerial-Event: pre_turn)',
              code: `// Request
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
              caption: 'post_turn request and response payloads (POST, X-Aerial-Event: post_turn)',
              code: `// Request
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
        },
        {
          id: 'mcp-servers-schema',
          title: 'MCP Server Registrations (mcp_servers)',
          lead: 'The top-level `mcp_servers` map attaches external Model Context Protocol servers to specific runtime targets.',
          paragraphs: [
            'Group each server under one of four supported target categories: `common`, `discord`, `voice`, or `ephemeral`. Config loading rejects any unrecognized category name.',
            'Each server entry supports either Streamable HTTP (`serverUrl` and optional `headers`) or stdio subprocess execution (`command`, optional `args`, and optional `env`).',
          ],
          tables: [
            {
              caption: 'Target categories (`mcp_servers.<TARGET>`)',
              headers: ['Target Key', 'Attached Runtime Targets'],
              rows: [
                [
                  '`mcp_servers.common`',
                  'Attached to Discord and voice targets only. Ephemeral runs do not inherit `common` servers; list any server needed by ephemeral runs under `mcp_servers.ephemeral`.',
                ],
                ['`mcp_servers.discord`', 'Attached only to Discord turns.'],
                ['`mcp_servers.voice`', 'Attached only to voice sessions.'],
                ['`mcp_servers.ephemeral`', 'Attached to ephemeral or background worker runs.'],
              ],
            },
            {
              caption: 'Server transport fields',
              headers: ['Field', 'Transport', 'Type', 'Description'],
              rows: [
                ['`serverUrl`', 'HTTP', 'string', 'Streamable HTTP endpoint URL.'],
                ['`headers`', 'HTTP', 'map of strings', 'Optional HTTP headers sent with each request.'],
                ['`command`', 'stdio', 'string', 'Executable command for the local MCP subprocess.'],
                [
                  '`args`',
                  'stdio',
                  'list of strings',
                  'Optional command-line arguments passed to `command`.',
                ],
                [
                  '`env`',
                  'stdio',
                  'map of strings',
                  'Optional environment variables passed to the subprocess.',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Registering HTTP and stdio MCP servers by target category',
              code: `mcp_servers:
  common:
    docs_search:
      serverUrl: https://mcp.internal.example/docs
      headers:
        Authorization: "Bearer \${DOCS_MCP_TOKEN}"
  discord:
    local_helper:
      command: /usr/local/bin/helper-mcp
      args:
        - --read-only`,
            },
          ],
          callout: {
            type: 'warning',
            title: 'Reference Secrets via Environment Interpolation',
            text: 'Never commit plaintext API tokens inside `mcp_servers` `headers` or `env` maps. Use `${ENV_VAR}` interpolation backed by Infisical secrets; all resolved `env` and `headers` values are automatically added to the runtime secret redaction pool.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'configuration',
          label: 'Declarative Configuration & LKGC',
          relation: 'tutorial',
        },
        {
          categoryId: 'using-and-customizing',
          pageId: 'multi-engine-cli',
          label: 'Multi-Engine CLI & Model Routing',
          relation: 'how-to',
        },
        {
          categoryId: 'using-and-customizing',
          pageId: 'mcp-and-webhooks',
          label: 'MCP Servers & Lifecycle Webhooks',
          relation: 'how-to',
        },
        {
          categoryId: 'security',
          pageId: 'read-only-workspaces',
          label: 'Read-Only Workspaces & Scratch Clones',
          relation: 'how-to',
        },
        {
          categoryId: 'operations',
          pageId: 'upgrades-backups-lkgc',
          label: 'Upgrades, Backups & LKGC Fallback',
          relation: 'how-to',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
      ],
    },
  ],
};
