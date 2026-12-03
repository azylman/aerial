import type { HandbookCategory } from './types';

export const SECURITY_CATEGORY: HandbookCategory = {
  id: 'security',
  number: 4,
  title: 'Security & Guardrails',
  summary:
    'Read-only mounts, fail-closed GitHub push proxy, multi-layer secret redaction, pre-tool hooks, and RBAC.',
  pages: [
    {
      id: 'read-only-workspaces',
      title: 'Read-Only Mounts & Scratch Workspaces',
      summary:
        'Enforce immutable mounted repositories and isolate all agent edits inside ephemeral scratch clones.',
      sections: [
        {
          id: 'kernel-ro-mounts',
          title: 'Kernel-Enforced Read-Only Mounts',
          lead: 'Kubernetes mounts live repository directories as read-only volumes inside the execution pod.',
          paragraphs: [
            'The cluster mounts `/share/aerial` and `/share/aerial-config` with `readOnly: true` in the pod manifest. A background git-sync container updates these directories from the remote default branch.',
            'The Linux kernel enforces this read-only boundary on every process inside the container. Any direct file write or local git mutation under `/share/` fails immediately with `EROFS: Read-only file system`.',
          ],
          bullets: [
            'Mount `/share/aerial` and `/share/aerial-config` with `readOnly: true` in every agent container.',
            'Block direct commits, rebases, and file edits inside the live mounted directories.',
            'Rely on the kernel boundary even if a shell command bypasses higher-level hooks.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Read-only repository volume mounts in the execution pod spec',
              code: `volumeMounts:
  - name: aerial-repo
    mountPath: /share/aerial
    readOnly: true
  - name: aerial-config-repo
    mountPath: /share/aerial-config
    readOnly: true`,
            },
          ],
        },
        {
          id: 'scratch-workspace-init',
          title: 'Initialize an Ephemeral Scratch Clone',
          lead: 'Use `scripts/aerial-pr.sh init` to create an isolated writable clone for every change.',
          paragraphs: [
            'The `scripts/aerial-pr.sh init` command clones the target repository over the loopback Git proxy into `/data/scratch/`. The script sets `chmod 700` permissions on the scratch directory and checks out a fresh feature branch.',
            'The script also prunes stale scratch directories older than 24 hours on startup. Agents perform all edits, builds, and tests inside the scratch directory.',
          ],
          bullets: [
            'Run `scripts/aerial-pr.sh init <repo>` before editing any repository file.',
            'Pass `--branch <name>` when continuing work on an existing feature branch.',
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
            'Before pushing a branch, `scripts/aerial-pr.sh submit` stages all changes except `PR_DESCRIPTION.md` and runs `./scripts/verify.sh --staged`. If verification fails, the script aborts the push and keeps the scratch directory for debugging.',
            'After the Pull Request opens cleanly, an exit trap shuts down any local Bazel server and deletes the scratch directory.',
          ],
          bullets: [
            'Write a clear summary in `PR_DESCRIPTION.md` at the root of the scratch directory.',
            'Run `./scripts/verify.sh --staged` locally before submitting the branch.',
            'Run `scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>"` to push and open the Pull Request.',
          ],
          callout: {
            type: 'important',
            title: 'Zero Direct Mutations on Main',
            text: 'Agents never push directly to the default branch. Every repository change travels through a scratch clone, local verification, and a reviewed Pull Request.',
          },
        },
      ],
    },
    {
      id: 'github-push-proxy',
      title: 'Loopback GitHub Egress & Git Push Proxy',
      summary:
        'Scan outbound git pushes for leaked credentials and mediate GitHub API access over loopback.',
      sections: [
        {
          id: 'loopback-egress-routes',
          title: 'Loopback-Only Proxy Endpoints',
          lead: 'The execution engine exposes GitHub proxy routes exclusively on pod loopback.',
          paragraphs: [
            'The proxy registers three internal routes behind `httpkit.LoopbackOnly`: `/internal/github-api/`, `/internal/github-git/`, and `/internal/github-ghcr-token`. External pods and network clients cannot reach these endpoints.',
            'Agent subprocesses never receive a raw GitHub Personal Access Token (PAT) in their environment. All git operations and Pull Request API calls route through the local loopback proxy.',
          ],
          bullets: [
            'Route Git smart-HTTP clone, fetch, and push traffic through `/internal/github-git/`.',
            'Route GitHub REST API requests through `/internal/github-api/`.',
            'Restrict `/internal/github-ghcr-token` to `GET` requests with `pull` scope on `ghcr.io`.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Inspect the loopback remote URL configured by scripts/aerial-pr.sh init',
              code: `git -C "$SCRATCH_DIR" remote get-url origin
# http://127.0.0.1:<loopback-port>/internal/github-git/<owner>/<repo>.git`,
            },
          ],
        },
        {
          id: 'fail-closed-push-scan',
          title: 'Fail-Closed Outbound Secret Scanning',
          lead: 'The proxy inspects every outbound git packfile and API write body before forwarding traffic.',
          paragraphs: [
            'When an agent pushes commits, `GitHandler` scans the outbound packfile with `scanGitPush` for registered secret values and credential patterns. When an agent writes to the GitHub API, `APIHandler` scans the request body with `scanAPIWrite`.',
            'If a scan detects a secret or encounters a scanner error, the proxy fails closed and rejects the request. No unverified payload reaches `https://github.com` or `https://api.github.com`.',
          ],
          bullets: [
            'Scan every outbound git push packfile before forwarding bytes to GitHub.',
            'Scan every outbound GitHub REST API write payload for leaked tokens.',
            'Reject the request immediately if a secret matches or if the secret pool fails to load.',
          ],
          callout: {
            type: 'warning',
            title: 'Fail-Closed Enforcement',
            text: 'If the proxy cannot load the active secret pool, it blocks outbound writes with HTTP 503 instead of passing traffic unscanned.',
          },
        },
        {
          id: 'ephemeral-auth-injection',
          title: 'Ephemeral In-Memory Authentication',
          lead: 'The proxy injects authentication headers in memory and never writes tokens to disk.',
          paragraphs: [
            'On each allowed request, the proxy reads the GitHub PAT from the live configuration snapshot in process memory. The proxy attaches a `Basic` header with `x-access-token` for Git smart-HTTP or a `token` header for REST API calls.',
            'The `.git/config` file inside every scratch clone contains only the plain loopback URL. No credential helper or plaintext token exists on disk.',
          ],
          bullets: [
            'Read the GitHub PAT just-in-time from the live configuration snapshot.',
            'Inject the upstream `Authorization` header strictly in memory.',
            'Verify that `.git/config` never stores a token or password.',
          ],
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
          lead: 'The `hook-guard` binary inspects tool calls before execution and blocks unsafe actions.',
          paragraphs: [
            'The execution engine registers `hook-guard` in `scripts/hooks/hooks.json` for `PreInvocation`, `PreToolUse`, and `PostToolUse` events. Because `hook-guard` is a compiled Go binary, it evaluates rules in milliseconds with zero shell-script overhead.',
            'Each guard mode targets a specific operational risk. The hook exits non-zero to deny a tool call and returns a clear reason to the agent.',
          ],
          bullets: [
            'Run `hook-guard share` to block file writes targeting `/share/` mounts.',
            'Run `hook-guard schedule` to block ephemeral CLI timers in favor of the persistent scheduler.',
            'Run `hook-guard search` to block unbounded recursive scans across large directories.',
            'Run `hook-guard commit` to enforce safe commit and submission boundaries.',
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
          title: 'Loopback MCP Egress Scanning',
          lead: 'Pre-tool hooks scan outbound MCP arguments against the loaded secret pool.',
          paragraphs: [
            'Agent turns cannot read registered secret values directly. When an agent invokes a blocklisted MCP server, `hook-guard` posts the tool arguments to `/internal/guard/egress-scan` on pod loopback.',
            'The loopback handler checks the payload against the active sanitizer pool and custom regex patterns. If a secret appears or the pool is empty, the handler blocks the tool call.',
          ],
          bullets: [
            'List sensitive external MCP destinations under `egress_scan.blocked_mcp` in `config.yaml`.',
            'Inspect MCP tool arguments over loopback before the tool call executes.',
            'Fail closed with HTTP 503 if no registered secret values exist in memory.',
          ],
        },
        {
          id: 'discord-admin-rbac',
          title: 'Discord Admin RBAC Enforcement',
          lead: 'The ingress layer resolves every Discord sender against the `admin_users` allowlist.',
          paragraphs: [
            'Every inbound Discord message carries an `is_admin` boolean flag resolved from `admin_users` in `config.yaml`. Standard users can hold conversations and run read-only queries.',
            'Only verified administrators with `is_admin: true` can modify repositories, alter persistent schedules, or change cluster infrastructure. Non-admin requests for privileged actions fail immediately.',
          ],
          bullets: [
            'Add trusted operator Discord user IDs to `admin_users` in `config.yaml`.',
            'Reject infrastructure, configuration, and schedule mutations when `is_admin` is `false`.',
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
    },
  ],
};
