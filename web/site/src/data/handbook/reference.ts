import { type HandbookCategory } from './types';

export const REFERENCE_CATEGORY: HandbookCategory = {
  id: 'reference',
  number: 6,
  title: 'Reference',
  summary:
    'Complete reference for built-in agent tools, standard MCP capabilities, and repository helper scripts.',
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
            'Run scripts/aerial-pr.sh to clone an isolated scratch workspace, verify staged changes, and open a pull request without writing tokens to disk.',
          ],
          bullets: [
            'Run ./scripts/quickstart.sh to create the private config repository, install k3s and Flux CLI, seed bootstrap secrets, and start cluster reconciliation.',
            'Run ./scripts/aerial-pr.sh init <repo> to create an isolated scratch clone on a new feature branch.',
            'Run ./scripts/aerial-pr.sh submit <scratch_dir> "<title>" to verify staged files, commit, push, and open a pull request.',
            'Run ./scripts/aerial-pr.sh override-roborev <pr_number> "<rebuttal>" to record a technical override comment and rerun failed review jobs.',
            'Run ./scripts/verify.sh --staged to format staged Go files, check Bazel files, run linters, enforce test coverage, and build the documentation bundle when you stage web/site/ or web/theme/ files. Run ./scripts/verify.sh without --staged to always build the documentation bundle.',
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
    },
  ],
};
