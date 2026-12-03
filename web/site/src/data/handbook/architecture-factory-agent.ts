import type { HandbookPage } from './types';

export const ARCHITECTURE_FACTORY_AGENT_PAGES: readonly HandbookPage[] = [
  {
    id: 'task-graph',
    title: 'Shared Task Graph & DAG Queue',
    summary:
      'Dependency-aware backlog tracking, ready queues, and semantic task search backed by Vikunja.',
    sections: [
      {
        id: 'task-graph-dag-model',
        title: 'Dependency-Aware Backlog Tracking',
        lead: 'Vikunja and PostgreSQL 19 store every deferred task as a node in a directed acyclic graph.',
        paragraphs: [
          'The task graph service separates deferred backlog items from active build execution. Each task stores a title, scope description, status, and explicit blocker links.',
          'Directed edges model prerequisite work across repositories and services. A task stays blocked until every upstream dependency closes.',
        ],
        steps: [
          'Create tasks with explicit acceptance criteria and target repository names.',
          'Link dependent tasks so the graph prevents out-of-order execution.',
          'Claim a task before starting work to prevent duplicate effort across agents.',
        ],
      },
      {
        id: 'task-graph-ready-queue',
        title: 'Ready Queue & Semantic Search',
        lead: 'Agents query the ready queue to find unblocked work without scanning the full backlog.',
        paragraphs: [
          'The ready queue filters out closed items, claimed items, and items with open blockers. An agent picks the highest-priority ready task and claims ownership.',
          'Semantic task search embeds task titles and descriptions in PostgreSQL 19 with `pgvector`. Agents find related prior work even when wording differs.',
        ],
        codeSnippets: [
          {
            language: 'json',
            caption: 'Example MCP tool sequence for claiming unblocked work',
            code: `{
  "step_1": { "tool": "ready", "args": {} },
  "step_2": { "tool": "claim", "args": { "id": 42 } },
  "step_3": {
    "tool": "close",
    "args": {
      "id": 42,
      "resolution": "completed",
      "reason": "Shipped and verified in PR"
    }
  }
}`,
          },
        ],
        callout: {
          type: 'note',
          title: 'Backlog vs. Active Execution',
          text: 'Use the task graph for deferred epics and parked follow-ups. Use the build orchestrator for active multi-PR execution.',
        },
      },
    ],
    relatedPages: [
      {
        categoryId: 'getting-started',
        pageId: 'first-hour',
        label: 'Your First Hour with Aerial',
        relation: 'tutorial',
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
    id: 'tiered-review',
    title: 'Tiered Complexity & Code Review Panel',
    summary:
      'Routing changes across Tiers 0 to 3 with automated multi-agent plan and diff review panels.',
    sections: [
      {
        id: 'tiered-review-routing',
        title: 'Routing Changes Across Tiers 0 to 3',
        lead: 'Change scope determines the required planning depth and review gates before any commit lands.',
        paragraphs: [
          'Every engineering change maps to one of four complexity tiers. Small configuration edits move fast, while cross-service refactors pass stricter checks.',
          'An agent re-tiers a task upward immediately if implementation reveals hidden schema, API, or multi-repository impact.',
        ],
        tables: [
          {
            caption: 'Engineering complexity tiers and required review gates',
            headers: ['Tier', 'Change Scope', 'Required Gates'],
            rows: [
              ['Tier 0', 'Documentation or config edits up to 5 lines in one file.', 'Local `./scripts/verify.sh --staged`, CI checks, and `roborev` (no multi-agent plan review).'],
              ['Tier 1', 'Focused bug fixes and small features within one service.', 'Local verification, CI checks, and `roborev` (no multi-agent plan review).'],
              ['Tier 2', 'Multi-file features, new endpoints, and cross-repository rollouts.', 'Multi-agent plan review, CI checks, and `roborev`.'],
              [
                'Tier 3',
                'Diffs over 200 lines, schema migrations, breaking APIs, service topology changes, and core queue or runner logic changes.',
                'Multi-agent plan review, explicit human approval before coding, CI checks, and `roborev`.',
              ],
            ],
          },
        ],
      },
      {
        id: 'tiered-review-panel',
        title: 'Multi-Agent Review Panels & Automated PR Review',
        lead: 'Independent reviewers check plans and diffs before pull requests merge.',
        paragraphs: [
          'For Tier 2 and Tier 3 work, a multi-agent review panel inspects the plan before code authoring starts. Separate reviewers check architecture, correctness, security, and test quality.',
          'After pull request creation, `roborev` runs automated code review against the diff. The reviewer flags regressions, missing tests, and invariant violations before auto-merge runs.',
        ],
        callout: {
          type: 'important',
          title: 'Zero-Bypass Verification',
          text: 'Run local verification and resolve every blocking review finding before merging any pull request.',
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
    id: 'multi-pr-orchestration',
    title: 'Multi-PR Cross-Repo Orchestration',
    summary:
      'Coordinating ordered multi-chunk builds across engine, configuration, and sidecar repositories.',
    sections: [
      {
        id: 'multi-pr-dag-chunks',
        title: 'DAG-Ordered Cross-Repo Builds',
        lead: 'The build orchestrator executes multi-PR changes as a dependency graph of isolated chunks.',
        paragraphs: [
          'A single build spans the core engine repository, the user configuration repository, and peripheral sidecar repositories. Each chunk specifies its target repository, target files, and upstream chunk dependencies.',
          'Disjoint chunks with no shared dependencies run in parallel in isolated scratch workspaces. Dependent chunks wait automatically until their prerequisites finish.',
        ],
        diagram: {
          id: 'factory-pipeline',
          caption:
            'Autonomous software factory pipeline from DAG chunk execution through Bazel CI, `roborev`, and Flux CD rollout.',
        },
        codeSnippets: [
          {
            language: 'json',
            caption: 'Two-step cross-repo build dependency definition',
            code: `{
  "chunks": [
    {
      "id": "add-engine-field",
      "repo": "aerial",
      "depends_on": []
    },
    {
      "id": "enable-user-config",
      "repo": "aerial-config",
      "depends_on": ["add-engine-field"]
    }
  ]
}`,
          },
        ],
      },
      {
        id: 'multi-pr-milestones',
        title: 'Two-Milestone Unblocking',
        lead: 'The build orchestrator distinguishes code merge from live cluster deployment.',
        paragraphs: [
          'Downstream PR chunks in any repository unblock as soon as the upstream pull request merges to `main`. This milestone lets follow-up code compile against merged types without waiting for cluster rollout.',
          'Action chunks wait until Flux CD reconciles the new container image and the upstream chunk completes. Insert an action chunk between an engine PR and a configuration PR when configuration requires live runtime deployment first.',
        ],
        bullets: [
          'Unblock downstream PR chunks in any repository on upstream merge.',
          'Gate configuration PRs on live deployment by inserting an action chunk between them.',
          'Amend pending chunks in place when scope changes mid-build.',
        ],
      },
    ],
    relatedPages: [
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
  {
    id: 'ci-cd-gitops',
    title: 'Declarative Migrations, CI & GitOps Deploy',
    summary:
      'Declarative Atlas schema migrations, GitHub Actions verification, and push-triggered Flux CD rollouts.',
    sections: [
      {
        id: 'ci-cd-declarative-migrations',
        title: 'Declarative Atlas Schema Migrations',
        lead: 'Database tables evolve strictly through declarative schema files rather than runtime DDL.',
        paragraphs: [
          'Each service owns its tables in `schema.sql` and never queries another service table directly. Atlas compares the desired schema against the migration history and generates versioned SQL files.',
          'Local verification blocks imperative DDL statements inside application code or startup hooks.',
        ],
        codeSnippets: [
          {
            language: 'bash',
            caption: 'Run local verification before submitting a pull request',
            code: './scripts/verify.sh --staged',
          },
        ],
      },
      {
        id: 'ci-cd-actions-flux',
        title: 'Bazel CI, Auto-Merge & Flux CD Rollouts',
        lead: 'GitHub Actions verifies every pull request before GitOps deploys the new image.',
        paragraphs: [
          'GitHub Actions runs Bazel build and test targets with remote build caching. Cached test outputs keep feedback fast across Go, Rust, and TypeScript packages.',
          'When all required checks and `roborev` pass, the repository merges the pull request automatically. A push webhook notifies Flux CD, which pulls the new container digest and rolls out updated pods.',
        ],
        steps: [
          'Run `./scripts/verify.sh --staged` locally before pushing.',
          'Verify all required GitHub Actions checks pass on the pull request.',
          'Let Flux CD reconcile cluster manifests automatically after merge.',
        ],
      },
    ],
    relatedPages: [
      {
        categoryId: 'operations',
        pageId: 'upgrades-backups-lkgc',
        label: 'Upgrades, Backups & LKGC Fallback',
        relation: 'how-to',
      },
      {
        categoryId: 'operations',
        pageId: 'troubleshooting',
        label: 'Troubleshooting & Recovery',
        relation: 'how-to',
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
    id: 'ingress-and-sessions',
    title: 'Stateless Ingress & Durable Sessions',
    summary:
      'Handling Discord, voice, and prompt ingress with crash-resilient Restate thread and dispatch sessions.',
    sections: [
      {
        id: 'ingress-and-sessions',
        title: 'Stateless Ingress & System-1 Triage',
        lead: 'The stateless ingress service accepts Discord, voice, and HTTP prompts without holding in-memory state.',
        paragraphs: [
          'The Discord gateway service forwards channel events to the stateless ingress service over internal HTTP. Voice and scheduled prompts enter through the same stateless front door.',
          'For ambient channels, a fast System-1 classifier evaluates each message before waking a full agent turn. Messages that do not require action drop immediately.',
        ],
        bullets: [
          'Keep the ingress layer stateless so replicas restart without losing active turns.',
          'Filter ambient channel traffic with System-1 triage before invoking heavy models.',
          'Forward accepted turns to the durable execution engine.',
        ],
      },
      {
        id: 'ingress-durable-sessions',
        title: 'Crash-Resilient Restate Sessions',
        lead: 'Restate virtual objects serialize turns per thread and recover automatically after pod restarts.',
        paragraphs: [
          'The durable execution engine runs thread sessions and dispatch sessions as Restate virtual objects. Each thread key processes one turn at a time so concurrent messages never corrupt session state.',
          'Restate journals every tool call and side effect to durable storage. If a worker pod crashes mid-turn, Restate replays completed steps and resumes execution without duplicating external actions.',
        ],
        callout: {
          type: 'tip',
          title: 'Ordered Per-Thread Execution',
          text: 'Keying each session by thread ID guarantees strict message ordering while allowing different threads to run concurrently.',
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
        categoryId: 'architecture',
        pageId: 'state-and-durability',
        label: 'PostgreSQL 19 & Restate Durable Execution',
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
    id: 'cognitive-memory',
    title: 'Hybrid RRF Memory & Dreaming',
    summary:
      'Reciprocal Rank Fusion semantic recall, memory reinforcement, and periodic dreaming consolidation.',
    sections: [
      {
        id: 'memory-hybrid-rrf',
        title: 'Reciprocal Rank Fusion & Power-Law Recency',
        lead: 'The semantic memory service combines vector similarity and full-text search into one ranked result list.',
        paragraphs: [
          'During recall, the semantic memory service runs a dense `pgvector` similarity search and a PostgreSQL full-text search in parallel. Reciprocal Rank Fusion merges both rankings without requiring manual score calibration.',
          'Non-destructive power-law recency weighting boosts recent memories while keeping older high-relevance facts retrievable. The engine never deletes historical facts during ranking.',
        ],
        diagram: {
          id: 'cognitive-memory',
          caption:
            'Cognitive memory pipeline from session turn through fact extraction, PostgreSQL 19 (`pgvector` + FTS hybrid), and context recall.',
        },
        bullets: [
          'Combine dense vector search with lexical full-text search via Reciprocal Rank Fusion.',
          'Apply power-law recency weighting so fresh context ranks higher without erasing old facts.',
          'Inject top-ranked memories into active turns before model inference.',
        ],
      },
      {
        id: 'memory-reinforcement-dreaming',
        title: 'Reinforcement & Clique Dreaming Consolidation',
        lead: 'Repeated recall strengthens useful facts, and periodic dreaming merges related clusters into durable knowledge.',
        paragraphs: [
          'Every time a memory helps answer a turn, the semantic memory service records a reinforcement signal. Frequently reinforced facts resist recency decay and surface reliably in future sessions.',
          'On a periodic schedule, the dreaming workflow groups closely related memories into cliques. The workflow replaces each clique with one or two synthesized facts, carries forward reinforcement strength up to 10, and deletes the source rows.',
        ],
        callout: {
          type: 'note',
          title: 'Strength-Preserving Consolidation',
          text: 'Clique dreaming deletes redundant source facts after inserting synthesized replacements and preserves reinforcement strength up to a cap of 10.',
        },
      },
    ],
    relatedPages: [
      {
        categoryId: 'getting-started',
        pageId: 'first-hour',
        label: 'Your First Hour with Aerial',
        relation: 'tutorial',
      },
      {
        categoryId: 'using-and-customizing',
        pageId: 'multimodal-io',
        label: 'Scheduling, Voice, Phone & Browser',
        relation: 'how-to',
      },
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
    ],
  },
];
