import type { HandbookCategory } from './types';

export const SECURITY_CATEGORY: HandbookCategory = {
  id: 'security',
  number: 4,
  title: 'Security & Guardrails',
  summary:
    'Protected repository mounts, GitHub egress push proxy, multi-layer secret redaction, pre-tool hooks, and RBAC.',
  pages: [
    {
      id: 'read-only-workspaces',
      title: 'Read-Only Mounts & Scratch Workspaces',
      summary:
        'Protect live synced repositories under `/share/` and isolate all agent edits inside ephemeral scratch clones.',
      sections: [
        {
          id: 'shared-repo-protection',
          title: 'Protected Shared Repository Mounts',
          lead: 'Background git-sync containers mirror live repositories into `/share/` while pre-tool hooks block direct edits.',
          paragraphs: [
            'The execution pod mounts the shared `share` volume at `/share`. Dedicated `git-sync` init containers mirror the core repository to `/share/aerial` and the configuration repository to `/share/aerial-config` from the remote default branch.',
            'To protect these synced trees from accidental mutation, `hook-guard share` intercepts file-write and shell commands targeting `/share/` and denies them before execution. Agents treat `/share/` as read-only reference trees and never edit files there.',
          ],
          bullets: [
            'Mount the shared `share` volume at `/share` in the execution pod.',
            'Use `git-sync` containers to keep `/share/aerial` and `/share/aerial-config` synchronized with `main`.',
            'Enforce write protection on `/share/` through the `hook-guard share` pre-tool hook.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Shared repository volume mount in the execution pod spec',
              code: `volumeMounts:
  - mountPath: /share
    name: share`,
            },
          ],
        },
        {
          id: 'scratch-workspace-init',
          title: 'Initialize an Ephemeral Scratch Clone',
          lead: 'Use `./scripts/aerial-pr.sh init` to create an isolated writable clone for every change.',
          paragraphs: [
            'The `./scripts/aerial-pr.sh init` command clones the target repository through the `egress-proxy` Git route into `/data/scratch/`. The script sets `chmod 700` permissions on the scratch directory and checks out a fresh feature branch.',
            'The script also prunes stale scratch directories older than 24 hours on startup. Agents perform all edits, builds, and tests inside the scratch directory.',
          ],
          steps: [
            'Run `./scripts/aerial-pr.sh init <REPO>` before editing any repository file.',
            'Pass `--branch <NAME>` when continuing work on an existing feature branch.',
            'Keep all code edits and build artifacts inside the returned `scratch_dir` path.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Create an isolated scratch workspace for the core repository',
              code: `/share/aerial/scripts/aerial-pr.sh init aerial`,
            },
          ],
        },
        {
          id: 'verify-and-submit',
          title: 'Verify and Submit Changes',
          lead: 'The submit command runs pre-flight checks, opens a Pull Request, and deletes the scratch directory.',
          paragraphs: [
            'Before pushing a branch, `./scripts/aerial-pr.sh submit` stages all changes except `PR_DESCRIPTION.md` and runs `./scripts/verify.sh --staged`. If verification fails, the script aborts the push and keeps the scratch directory for debugging.',
            'After the Pull Request opens cleanly, an exit trap shuts down any local Bazel server and deletes the scratch directory.',
          ],
          steps: [
            'Write a clear summary in `PR_DESCRIPTION.md` at the root of the scratch directory.',
            'Run `./scripts/verify.sh --staged` locally before submitting the branch.',
            'Run `./scripts/aerial-pr.sh submit <SCRATCH_DIR> "<COMMIT_MSG>"` to push and open the Pull Request.',
          ],
          callout: {
            type: 'important',
            title: 'Zero Direct Mutations on Main',
            text: 'Agents never push directly to the default branch. Every repository change travels through a scratch clone, local verification, and a reviewed Pull Request.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'cluster-bootstrap',
          label: 'Prerequisites & Cluster Bootstrap',
          relation: 'tutorial',
        },
        {
          categoryId: 'architecture',
          pageId: 'two-repo-gitops',
          label: 'Two-Repo GitOps Philosophy',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'ci-cd-gitops',
          label: 'Declarative Migrations, CI & GitOps Deploy',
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
      id: 'github-push-proxy',
      title: 'GitHub Egress & Git Push Proxy',
      summary:
        'Scan outbound git pushes for leaked credentials and mediate GitHub API access through the egress-proxy Service.',
      sections: [
        {
          id: 'loopback-egress-routes',
          title: 'Egress Proxy Endpoints',
          lead: 'The standalone `egress-proxy` Service exposes GitHub proxy routes on port `4029` to labelled client pods only.',
          paragraphs: [
            '`NewProxyMux` in `services/egress-proxy` registers four GitHub routes on port `4029`: `/internal/github-api/`, `/internal/github-git/`, `/internal/github-ghcr-token`, and `/internal/github-mcp`. The `egress-proxy-ingress-netpol` NetworkPolicy admits port `4029` traffic only from pods labelled `aerial.io/egress-proxy-client: "true"`; other pods cannot reach these routes.',
            'Health, metrics, and coverage routes listen on a separate admin port (`4031`). The `/-/reload` admin route is `httpkit.LoopbackOnly`.',
            'Agent subprocesses never receive a raw GitHub Personal Access Token (PAT) in their environment. Client pods find the proxy through `AERIAL_EGRESS_PROXY_URL`, and all git operations and Pull Request API calls route through it.',
          ],
          tables: [
            {
              caption: 'GitHub egress routes on egress-proxy port 4029',
              headers: ['Route', 'Upstream Target', 'Scope'],
              rows: [
                ['`/internal/github-git/`', '`https://github.com`', 'Git smart-HTTP clone, fetch, and scanned push traffic.'],
                ['`/internal/github-api/`', '`https://api.github.com`', 'GitHub REST API requests with write-body scanning.'],
                ['`/internal/github-ghcr-token`', '`ghcr.io`', '`GET` requests restricted to `pull` scope.'],
                ['`/internal/github-mcp`', '`http://github-mcp.aerial/mcp`', 'Streamable HTTP MCP requests with Bearer PAT injection, secret scanning, and destructive Actions method blocking.'],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Inspect the proxy remote URL configured by scripts/aerial-pr.sh init',
              code: `git -C "$SCRATCH_DIR" remote get-url origin
# http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<OWNER>/<REPO>.git`,
            },
          ],
        },
        {
          id: 'outbound-push-scan',
          title: 'Outbound Git Push and API Scanning',
          lead: 'The proxy inspects outbound git packfiles and API write bodies before forwarding traffic.',
          paragraphs: [
            'When an agent pushes commits, `GitHandler` scans the outbound packfile with `scanGitPush` against the registered secret pool in memory. When an agent writes to the GitHub API, `APIHandler` scans the request body with `scanAPIWrite`.',
            'Registered-value matching depends on the active secret pool loaded in memory, and the proxy returns HTTP 503 only when the GitHub PAT is not configured. Regex credential pattern rules apply only to public-repository pushes and writes; non-repository API paths such as GraphQL use registered-value matching only.',
          ],
          bullets: [
            'Scan every outbound git push packfile against registered secret values before forwarding to GitHub.',
            'Apply credential regex pattern rules on pushes and API writes targeting public repositories.',
            'Reject any matched outbound payload before it reaches `https://github.com` or `https://api.github.com`.',
          ],
          callout: {
            type: 'note',
            title: 'Public Repository Pattern Rules',
            text: 'The proxy checks registered secret values across all repository pushes and API writes. Regex credential pattern rules activate only for public repositories.',
          },
        },
        {
          id: 'ephemeral-auth-injection',
          title: 'Ephemeral In-Memory Authentication',
          lead: 'The proxy injects authentication headers in memory and never writes tokens to disk.',
          paragraphs: [
            'On each allowed request, the proxy reads the GitHub PAT from the live configuration snapshot in process memory. The proxy attaches a `Basic` header with `x-access-token` for Git smart-HTTP or a `token` header for REST API calls.',
            'The `.git/config` file inside every scratch clone contains only the plain proxy URL. No credential helper or plaintext token exists on disk.',
          ],
          bullets: [
            'Read the GitHub PAT on demand from the live configuration snapshot.',
            'Inject the upstream `Authorization` header strictly in memory.',
            'Verify that `.git/config` never stores a token or password.',
          ],
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'secrets-and-auth',
          label: 'Secrets & Infisical Authentication',
          relation: 'tutorial',
        },
        {
          categoryId: 'security',
          pageId: 'read-only-workspaces',
          label: 'Read-Only Mounts & Scratch Workspaces',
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
      id: 'secret-redaction',
      title: 'Secret Scrubbing & Telemetry Redaction',
      summary:
        'Strip sensitive tokens from child environments, logs, GitOps output, and OpenTelemetry spans.',
      sections: [
        {
          id: 'scoped-k8s-secrets',
          title: 'Scoped Per-Service Kubernetes Secrets',
          lead: 'Infisical and External Secrets Operator sync only the secrets each service requires.',
          paragraphs: [
            'Centralized secret storage lives in Infisical. External Secrets Operator syncs individual secrets into scoped per-service Kubernetes `Secret` objects inside the cluster.',
            'Non-secret operational settings live in declarative YAML files inside the configuration repository. Services reserve environment variables strictly for synced secrets and tokens.',
          ],
          diagram: {
            id: 'security-boundaries',
            caption:
              'Security boundaries linking admin authorization, Infisical + External Secrets Operator secret injection, log and token redaction, and hardened pods.',
          },
          bullets: [
            'Store all API keys, database passwords, and bot tokens in Infisical.',
            'Sync secrets into dedicated per-service Kubernetes `Secret` objects.',
            'Keep all non-secret feature flags and endpoints in YAML configuration files.',
          ],
        },
        {
          id: 'child-env-scrubbing',
          title: 'Child-Process Environment Scrubbing',
          lead: 'The execution runner strips secret environment variables before spawning any agent subprocess.',
          paragraphs: [
            'Before starting an agent CLI process, the runner filters the inherited environment. The filter removes explicit keys such as `GITHUB_PAT`, `DISCORD_TOKEN`, `DATABASE_URL`, `POSTGRES_PASSWORD`, and `INFISICAL_CLIENT_SECRET`.',
            'The filter also removes any variable whose name ends with `_SECRET`, `_TOKEN`, `_PASSWORD`, `_PASS`, `_PAT`, `_API_KEY`, or `_PRIVATE_KEY`.',
          ],
          bullets: [
            'Strip all exact secret keys from child-process environments before execution.',
            'Drop any environment variable matching a secret suffix pattern.',
            'Allow only explicitly audited passthrough keys required for isolated tooling.',
          ],
          codeSnippets: [
            {
              language: 'go',
              caption: 'Secret suffix patterns stripped from agent child environments',
              code: `var secretSuffixes = []string{
	"_SECRET",
	"_TOKEN",
	"_PASSWORD",
	"_PASS",
	"_PAT",
	"_API_KEY",
	"_PRIVATE_KEY",
}`,
            },
          ],
        },
        {
          id: 'regex-log-sanitizers',
          title: 'Regex Log and GitOps Sanitizers',
          lead: 'The shared sanitizer package scrubs credentials from logs, messages, and reconciliation output.',
          paragraphs: [
            'The `pkg/sanitizer` package matches known credential formats including GitHub PATs, Google API keys, OpenAI and Anthropic keys, Discord tokens, JWTs, and `x-access-token` URLs.',
            'The package also tracks registered runtime secret values along with their Base64 and URL-encoded variants. When a match occurs, the sanitizer replaces the secret with a masked placeholder.',
          ],
          bullets: [
            'Scrub container log streams and GitOps output through `pkg/sanitizer`.',
            'Match raw, Base64-encoded, and URL-escaped variants of registered tokens.',
            'Mask diagnostic token samples to preserve only the first two and last two characters.',
          ],
        },
        {
          id: 'otel-span-redaction',
          title: 'OpenTelemetry Span Redaction',
          lead: 'The OpenTelemetry collector redacts sensitive attributes before exporting traces.',
          paragraphs: [
            'All services send OTLP traces to the cluster OpenTelemetry collector. A redaction processor inspects span attributes and drops or masks sensitive values before forwarding spans to the trace store.',
            'This pipeline prevents credentials from leaking into long-term observability storage even if an upstream error message includes a raw header.',
          ],
          bullets: [
            'Route all service OTLP spans through the central OpenTelemetry collector.',
            'Apply attribute redaction rules before exporting spans to the trace backend.',
            'Keep the log and trace stores on the private LAN with zero public ingress.',
          ],
          callout: {
            type: 'tip',
            title: 'Defense in Depth Across Layers',
            text: 'Environment scrubbing prevents exposure at runtime, while log sanitizers and OTLP redaction catch accidental leaks before data leaves memory.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'secrets-and-auth',
          label: 'Secrets & Infisical Authentication',
          relation: 'tutorial',
        },
        {
          categoryId: 'operations',
          pageId: 'observability',
          label: 'Observability (Metrics, Logs & Traces)',
          relation: 'how-to',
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
      id: 'hook-guard-rbac',
      title: 'Pre-Tool hook-guard & Admin RBAC',
      summary:
        'Combine compiled Go pre-tool interception with multi-user admin privilege boundary enforcement.',
      sections: [
        {
          id: 'compiled-hook-guard',
          title: 'Compiled Go Pre-Tool Interception',
          lead: 'The `hook-guard` binary inspects tool calls before execution and returns a JSON decision.',
          paragraphs: [
            'The execution engine registers `hook-guard` in `scripts/hooks/hooks.json` for `PreInvocation`, `PreToolUse`, and `PostToolUse` events. Because `hook-guard` is a compiled Go binary, it evaluates rules in milliseconds with zero shell-script overhead.',
            'To deny a tool call, `hook-guard` exits with status `0` and writes a JSON deny decision to stdout. Unexpected internal errors fail open by printing an allow decision and exiting with status `1`.',
          ],
          tables: [
            {
              caption: 'Compiled hook-guard subcommands and enforcement boundaries',
              headers: ['Subcommand', 'Guardrail Scope'],
              rows: [
                ['`hook-guard share`', 'Blocks file writes and shell mutations targeting `/share/` mounts.'],
                ['`hook-guard schedule`', 'Blocks ephemeral CLI timers in favor of the persistent scheduler.'],
                ['`hook-guard search`', 'Blocks unbounded recursive scans across large directories.'],
                ['`hook-guard commit`', 'Scans outbound MCP tool arguments for leaked secrets.'],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'json',
              caption: 'Pre-tool hook registration in scripts/hooks/hooks.json',
              code: `{
  "share-guard": {
    "PreToolUse": [
      {
        "matcher": "edit_file|write_file|run_command",
        "hooks": [
          {
            "type": "command",
            "command": "hook-guard share",
            "timeout": 5
          }
        ]
      }
    ]
  }
}`,
            },
          ],
        },
        {
          id: 'mcp-egress-scan',
          title: 'MCP Egress Scanning',
          lead: 'Pre-tool hooks scan outbound MCP arguments against the loaded secret pool.',
          paragraphs: [
            'Agent turns cannot read registered secret values directly. When an agent invokes a blocklisted MCP server, `hook-guard` posts the tool arguments to `/internal/guard/egress-scan` on the `egress-proxy` Service (`AERIAL_EGRESS_PROXY_URL`, default `http://egress-proxy.default.svc.cluster.local:4029`).',
            'The handler checks the payload against the active sanitizer pool and custom regex patterns. If a secret appears or the pool is empty, the handler blocks the tool call.',
          ],
          bullets: [
            'List sensitive external MCP destinations under `egress_scan.blocked_mcp` in `config.yaml`.',
            'Inspect MCP tool arguments through `egress-proxy` before the tool call executes.',
            'Fail closed with HTTP 503 if no registered secret values exist in memory.',
          ],
        },
        {
          id: 'discord-admin-rbac',
          title: 'Discord Admin RBAC Policy',
          lead: 'The ingress layer resolves every Discord sender against the `admin_users` allowlist.',
          paragraphs: [
            'The ingress layer resolves each Discord sender against `admin_users` in `config.yaml` and injects an `is_admin` boolean flag into the turn prompt. Standard users can hold conversations and run read-only queries.',
            'System security rules in `rules/discord/05-security.md` instruct the agent to reject repository, schedule, and infrastructure mutations whenever `is_admin` is `false`. Pair this policy boundary with scoped Kubernetes RBAC for defense in depth.',
          ],
          bullets: [
            'Add trusted operator Discord user IDs to `admin_users` in `config.yaml`.',
            'Verify that `is_admin` is `true` before approving privileged configuration or infrastructure actions.',
            'Audit `admin_users` whenever household or team membership changes.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Administrator allowlist in config.yaml',
              code: `admin_users:
  - "123456789012345678"`,
            },
          ],
        },
        {
          id: 'k8s-service-accounts',
          title: 'Scoped Kubernetes ServiceAccounts',
          lead: 'Each cluster service runs under a dedicated ServiceAccount with least-privilege RBAC.',
          paragraphs: [
            'The `k8s/agent-rbac.yaml` manifest disables automatic token mounting on the `default` `ServiceAccount` by setting `automountServiceAccountToken: false`. Pods that do not need Kubernetes API access receive no cluster token.',
            'Workloads that interact with the Kubernetes API use dedicated `ServiceAccount` objects bound to minimal `Role` or `ClusterRole` permissions.',
          ],
          bullets: [
            'Set `automountServiceAccountToken: false` on the `default` `ServiceAccount`.',
            'Assign each core service its own dedicated `ServiceAccount`.',
            'Grant only the exact API groups, resources, and verbs each service requires.',
          ],
          callout: {
            type: 'note',
            title: 'Least-Privilege Cluster Identity',
            text: 'Disabling default token automounting ensures that helper sidecars and batch jobs cannot query the Kubernetes API unless explicitly granted a ServiceAccount.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'configuration',
          label: 'Configuring config.yaml & Persona',
          relation: 'tutorial',
        },
        {
          categoryId: 'using-and-customizing',
          pageId: 'mcp-and-webhooks',
          label: 'Custom MCP Servers & Channel Webhooks',
          relation: 'how-to',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
  ],
};
