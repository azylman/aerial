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
          lead: 'Use these four shell scripts in scripts/ to bootstrap clusters, submit pull requests, verify changes, and generate database migrations.',
          paragraphs: [
            'The quickstart.sh, verify.sh, and atlas-diff.sh scripts print usage instructions when you pass --help. The aerial-pr.sh script prints its usage line when you run it with no command.',
            'Run ./scripts/aerial-pr.sh to clone an isolated scratch workspace, verify staged changes, and open a pull request without writing tokens to disk.',
          ],
          bullets: [
            'Run ./scripts/quickstart.sh to create the private config repository, install k3s and Flux CLI, seed bootstrap secrets, and start cluster reconciliation.',
            'Run ./scripts/aerial-pr.sh init <repo> to create an isolated scratch clone on a new feature branch.',
            'Run ./scripts/aerial-pr.sh submit <scratch_dir> "<title>" to verify staged files, commit, push, and open a pull request.',
            'Run ./scripts/aerial-pr.sh override-roborev <pr_number> "<rebuttal>" to record a technical override comment and rerun failed review jobs.',
            'Run ./scripts/verify.sh --staged to format staged Go files, check Bazel files, run linters, and enforce coverage. The --staged flag builds the docs bundle only when staged changes touch web/site/ or web/theme/. Omit --staged to always build the docs bundle.',
            'Run ./scripts/atlas-diff.sh <migration_name> [target_dir] to diff declarative schema.sql changes against a temporary PostgreSQL 19 instance and validate migrations.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Initialize a scratch workspace, edit files, and submit a pull request',
              code: `SCRATCH_DIR=$(./scripts/aerial-pr.sh init aerial | jq -r .scratch_dir)
# Edit files inside "$SCRATCH_DIR"
printf '## Summary\nUpdate the reference handbook page.\n' > /tmp/pr-body.md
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
            text: 'Provide a PR_DESCRIPTION.md file in the scratch root or pass --body-file to ./scripts/aerial-pr.sh submit. The script rejects submissions with empty descriptions.',
          },
        },
        {
          id: 'built-in-mcp-servers',
          title: 'Built-in Agent MCP Servers',
          lead: 'Aerial connects the durable execution engine to modular Model Context Protocol (MCP) servers over Streamable HTTP.',
          paragraphs: [
            'Each MCP server exposes focused, schema-validated tools so agents inspect infrastructure, manage code, and coordinate workflows safely.',
            'Configure optional third-party MCP servers in config.yaml while core platform MCP servers stay wired by default.',
          ],
          bullets: [
            'Kubernetes MCP: List pods, inspect cluster events, read container logs, and check node resource usage.',
            'GitHub MCP: Read repository files, inspect commits, list pull requests, and post issue or review comments.',
            'Discord MCP: List servers, inspect forum posts, and manage channel messages.',
            'Infisical MCP: List projects, read secret paths, create secrets, and rotate credentials.',
            'Shared Task Graph MCP: Create, claim, link, search, and close backlog tasks across a dependency graph.',
            'Telemetry MCPs: Query metrics from VictoriaMetrics, search structured logs in VictoriaLogs, and inspect spans in VictoriaTraces.',
            'Headless Browser MCP: Navigate web pages, capture screenshots, inspect snapshots, and interact with browser elements.',
            'Persistent Scheduler MCP: Create one-time reminders, recurring schedules, background heartbeats, and deterministic event watches.',
            'Semantic Memory MCP: Store durable household or engineering facts and retrieve relevant context with vector search.',
            'Multi-PR Build Orchestrator MCP: Create, inspect, append, retry, and cancel ordered multi-repository build pipelines.',
          ],
        },
        {
          id: 'bazel-build-and-test-targets',
          title: 'Bazel Build and Test Targets',
          lead: 'Bazel builds and tests Go services, shared packages, and the web/site documentation application with hermetic caching.',
          paragraphs: [
            'Run targeted Bazel commands during local iteration, then run ./scripts/verify.sh --staged before you submit a pull request.',
            'The web/site targets run TypeScript type checking, Vitest unit tests with coverage enforcement, and the Vite production bundle.',
          ],
          bullets: [
            'Run bazel test //... to execute all Go and web test targets across the monorepo.',
            'Run bazel test --test_tag_filters=go-lint //... to execute Go static analysis and lint targets.',
            'Run bazel coverage --test_tag_filters="-go-lint" //... to collect code coverage data for the coverage gate.',
            'Run bazel test //web/site:typecheck_test //web/site:site_test to verify TypeScript types and Vitest coverage for web/site.',
            'Run bazel build //web/site:dist to compile the static web/site production bundle.',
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
            'Store all non-secret settings in config.yaml and services/**/*.yaml inside your private config repository. Never add ad-hoc environment variables for operational flags.',
            'Store all API tokens, bot credentials, and database passwords in Infisical. External Secrets Operator syncs those secrets into scoped per-service Kubernetes Secrets.',
          ],
          bullets: [
            'Set GITHUB_PAT and DISCORD_BOT_TOKEN before running ./scripts/quickstart.sh, or enter both tokens at the interactive prompt.',
            'Set optional quickstart variables GITHUB_OWNER, AERIAL_CONFIG_REPO, KUBECONFIG, or AERIAL_WAIT_TIMEOUT to customize cluster bootstrap.',
            'Set ATLAS_DEV_URL when running ./scripts/atlas-diff.sh against an existing PostgreSQL 19 dev database instead of a temporary instance.',
            'Edit config.yaml in your private config repository to update model selection, timezone, channel wake modes, and MCP registrations.',
          ],
          callout: {
            type: 'warning',
            title: 'Zero Plaintext Tokens on Disk',
            text: 'Never write GITHUB_PAT or other credentials into .git/config, YAML manifests, or source files. Pass Git credentials through ephemeral in-memory authentication only.',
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
        'Field-by-field reference for top-level runtime settings, channel policies, lifecycle hooks, ambient context, and MCP server registrations in config.yaml.',
      sections: [
        {
          id: 'top-level-runtime-and-engine',
          title: 'Top-Level Runtime, Model, and Engine Settings',
          lead: 'Top-level keys in config.yaml control the default model, timezone, admin access, CLI execution engine, and worker limits.',
          paragraphs: [
            'Place config.yaml at the root of your private configuration repository. The runtime reloads valid changes automatically and keeps the Last Known Good Configuration (LKGC) if parsing or validation fails.',
            'Environment variables override matching scalar fields at startup, while non-secret operational settings belong in config.yaml.',
          ],
          bullets: [
            'model (string): Primary LLM model identifier. Default: gemini-3.6-flash-low.',
            'low_effort_model (string): Model used for channels set to effort: low. Default: gemini-3.8-flash-low.',
            'medium_effort_model (string): Model used for channels set to effort: medium. Default: gemini-3.8-flash-medium.',
            'timezone (string): IANA timezone used to localize user-facing timestamps and schedules. Default: America/Los_Angeles.',
            'system_channel (string): Discord channel name or ID that receives system alerts and config parse diagnostics. Default: aerial-dev.',
            'admin_users (list of strings): Discord user IDs or handles granted admin privileges. Matching is case-insensitive and ignores a leading @. Default: [].',
            'engine (string): Process-wide CLI execution engine. Supported values: agy, claude, codex, muse. Default: agy.',
            'agy_bin, claude_bin, codex_bin, muse_bin (strings): Binary names or paths for each CLI engine. Defaults: agy, claude, codex, muse.',
            'credential_sources (object): Explicit credential inputs for oauth, codex, and optional muse. Each entry specifies either path (non-blank file path) or disabled: true.',
            'turn_timeout_minutes (integer): Per-attempt turn duration cap in minutes. Value 0 (unset) resolves to 120; maximum allowed value is 240.',
            'daemon_idle_timeout (duration): Idle duration before a worker daemon shuts down. Default: 24h.',
            'max_concurrent_daemons (integer): Maximum concurrent worker daemons. Default: 40.',
            'max_background_task_duration (duration): Maximum duration for background tasks. Default: 2h.',
            'classifier_protocol (string): Ambient triage classifier protocol. Supported values: systemone or ollama. When set to systemone, classifier_url is required.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Top-level runtime, model, and engine configuration',
              code: `model: gemini-3.6-flash-low
low_effort_model: gemini-3.8-flash-low
medium_effort_model: gemini-3.8-flash-medium
timezone: America/Los_Angeles
system_channel: aerial-dev
engine: agy
turn_timeout_minutes: 120
admin_users:
  - "123456789012345678"`,
            },
          ],
          callout: {
            type: 'note',
            title: 'LKGC Validation Safeguard',
            text: 'If a commit introduces an invalid turn_timeout_minutes value, an unsupported classifier_protocol, or malformed YAML, the runtime rejects the reload, keeps the previous valid snapshot in memory, and posts an alert to system_channel.',
          },
        },
        {
          id: 'channel-policies',
          title: 'Channel Policies (channels.<name>)',
          lead: 'The channels map defines per-channel interaction modes, effort tiers, wake behavior, and bot filtering.',
          paragraphs: [
            'Define a channels.default entry in every config.yaml file. Config validation fails if channels.default is missing.',
            'Override policies for specific channels by Discord channel ID or normalized channel name (lowercased, without a leading #). Any field omitted on a specific channel inherits its value from channels.default.',
          ],
          bullets: [
            'mode (string): Channel interaction mode. Canonical values: threads, channel, ignore, disabled (also accepts thread, classifier, mention). Required on channels.default with no default; specific channels may omit mode to inherit from channels.default.',
            'effort (string): Reasoning effort tier for the channel. Supported values: low, medium, high. Default: high.',
            'wake_mode (string): Controls when the assistant wakes. Canonical values: mention (aliases: mentions, direct), classifier (alias: ambient), all (alias: always). When omitted, mode derives the wake mode (threads -> all, channel/classifier -> classifier, mention -> mention, ignore/disabled -> ignore).',
            'ignore_bots (boolean): Ignores messages authored by bots when true. Omitting ignore_bots from a configured channels.default leaves bots allowed (false); set ignore_bots: true explicitly to ignore bot messages.',
            'ambient_wake_threshold (float): Classifier confidence threshold between 0.0 and 1.0. Defaults to 0.50 for channel or classifier mode and 0.0 otherwise.',
            'no_progress_cards (boolean): Disables live Discord progress checklist cards in the channel when true. Default: false.',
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
            text: 'Always include channels.default with a valid mode. Config validation rejects any config.yaml that omits channels.default or sets ambient_wake_threshold outside 0.0 to 1.0.',
          },
        },
        {
          id: 'channel-hooks-and-ambient-context',
          title: 'Channel Lifecycle Hooks and Ambient Context',
          lead: 'Each channel policy supports optional HTTP lifecycle webhooks under hooks and pre-turn tool enrichment under ambient_context.',
          paragraphs: [
            'Both hooks and ambient_context inherit from channels.default when left unset on a specific channel policy. Each hook endpoint requires a valid http or https URL.',
            'Use ambient_context to run read-only MCP tools before a turn and inject the rendered template output into the prompt context.',
          ],
          bullets: [
            'hooks.on_wake (WebhookEndpoint): Runs before wake classification to override wake, drop, or classify decisions.',
            'hooks.pre_turn (WebhookEndpoint): Runs before turn execution to allow, retry, or drop a turn and optionally inject context.',
            'hooks.post_turn (WebhookEndpoint): Runs after turn completion for fire-and-forget telemetry or auditing.',
            'WebhookEndpoint fields: url (required http/https URL), timeout_ms (non-negative integer, defaults to 3000 when unset or <= 0), and on_timeout (proceed, drop, retry, classify, or wake).',
            'ambient_context.cache_ttl (duration string): Cache lifetime for fetched ambient context results.',
            'ambient_context.timeout_ms (integer): Timeout in milliseconds for ambient context tool calls.',
            'ambient_context.template_path / template (string): Path to a template file or inline template string used to format tool results.',
            'ambient_context.tools (list): Tool calls to run, each with name, optional server, tool, and optional arguments map.',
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
          ],
        },
        {
          id: 'mcp-servers-schema',
          title: 'MCP Server Registrations (mcp_servers)',
          lead: 'The top-level mcp_servers map attaches external Model Context Protocol servers to specific runtime targets.',
          paragraphs: [
            'Group each server under one of four supported target categories: common, discord, voice, or ephemeral. Config loading rejects any unrecognized category name.',
            'Each server entry supports either Streamable HTTP (serverUrl and optional headers) or stdio subprocess execution (command, optional args, and optional env).',
          ],
          bullets: [
            'mcp_servers.common: Servers attached to Discord and voice targets only. Ephemeral runs do not inherit common servers; list any server needed by ephemeral runs under mcp_servers.ephemeral.',
            'mcp_servers.discord: Servers attached only to Discord turns.',
            'mcp_servers.voice: Servers attached only to voice sessions.',
            'mcp_servers.ephemeral: Servers attached to ephemeral or background worker runs.',
            'HTTP server fields: serverUrl (endpoint URL) and headers (key-value map of HTTP headers).',
            'Stdio server fields: command (executable), args (list of arguments), and env (key-value map of environment variables).',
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
            text: 'Never commit plaintext API tokens inside mcp_servers headers or env maps. Use ${ENV_VAR} interpolation backed by Infisical secrets; all resolved env and header values are automatically added to the runtime secret redaction pool.',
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
