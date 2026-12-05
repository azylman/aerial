import type { HandbookPage } from './types';

export const ARCHITECTURE_PLATFORM_PAGES: readonly HandbookPage[] = [
  {
    id: 'two-repo-gitops',
    title: 'Two-Repo GitOps Philosophy',
    summary:
      'Separate the generic open-source engine repository from private user configuration, rules, and cluster manifests.',
    sections: [
      {
        id: 'repo-boundary',
        title: 'Engine Repository Versus Configuration Repository',
        lead: 'Aerial splits generic platform code from private user state across two Git repositories.',
        paragraphs: [
          'The open-source engine repository (`azylman/aerial`) holds Go services, shared libraries, base rules, built-in skills, and cluster manifests. Every file in `azylman/aerial` stays domain-agnostic and free of personal data.',
          'The private configuration repository (`aerial-config`) holds `config.yaml`, persona rules, channel instructions, custom skills, and environment overlays. Flux CD and `git-sync` reconcile both repositories into the cluster.',
        ],
        diagram: {
          id: 'two-repo-gitops',
          caption:
            'Two-repository GitOps flow from `azylman/aerial` and `aerial-config` through Flux CD and `git-sync` into cluster workloads.',
        },
        bullets: [
          'Store reusable service code, schemas, and base manifests in `azylman/aerial`.',
          'Store user settings, persona overrides, and private overlays in `aerial-config`.',
          'Keep secrets out of both repositories by syncing credentials through Infisical and External Secrets Operator.',
        ],
      },
      {
        id: 'two-step-feature-rule',
        title: 'Two-Step Feature Rule',
        lead: 'Cross-repository changes ship engine support first and enable private configuration second.',
        paragraphs: [
          'When a feature spans both repositories, the build orchestrator merges the upstream engine pull request before the configuration pull request. This order prevents `aerial-config` from referencing fields or endpoints that the running services do not support yet.',
          'Each step runs as an ordered chunk inside one multi-chunk build. Flux CD deploys the merged engine change before the configuration chunk activates the new behavior.',
        ],
        callout: {
          type: 'important',
          title: 'Preserve Forward Compatibility',
          text: 'Add new schema fields and configuration keys with safe defaults in `azylman/aerial` before you enable them in `aerial-config`.',
        },
      },
      {
        id: 'rule-and-skill-precedence',
        title: 'Rule and Skill Precedence',
        lead: 'Runtime loaders resolve instructions from the most specific scope down to base engine defaults.',
        paragraphs: [
          'Channel instructions in `aerial-config/channels/` take top priority for active Discord channels and threads. User rules in `aerial-config/rules/` override base engine rules in `azylman/aerial/rules/`.',
          'Custom skills in `aerial-config/custom-skills/` shadow built-in skills that share the same name. This hierarchy lets operators customize behavior without forking the engine repository.',
        ],
        tables: [
          {
            caption: 'Instruction and skill precedence from highest to lowest',
            headers: ['Priority', 'Scope', 'Source Path'],
            rows: [
              ['1 (Highest)', 'Channel instructions', '`aerial-config/channels/<CHANNEL>.md`'],
              [
                '2',
                'Engine-specific Discord rules',
                '`aerial-config/rules/discord/<ENGINE>/` and `azylman/aerial/rules/discord/<ENGINE>/`',
              ],
              ['3', 'User persona and identity rules', '`aerial-config/rules/`'],
              ['4 (Base)', 'Core platform invariants', '`azylman/aerial/rules/`'],
            ],
          },
        ],
      },
    ],
    relatedPages: [
      {
        categoryId: 'getting-started',
        pageId: 'closed-loop-thesis',
        label: 'Architecture & Closed-Loop Thesis',
        relation: 'tutorial',
      },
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
        pageId: 'config-yaml-reference',
        label: 'config.yaml Schema Reference',
        relation: 'reference',
      },
    ],
  },
  {
    id: 'gateway-routing',
    title: 'Gateway Routing & Service Discovery',
    summary:
      'NGINX Gateway Fabric routing, CoreDNS internal resolution, and LAN versus edge ingress separation.',
    sections: [
      {
        id: 'lan-versus-edge-gateways',
        title: 'LAN Gateway Versus Edge Gateway',
        lead: 'Aerial isolates internal operator dashboards from external webhook traffic with two separate Gateways.',
        paragraphs: [
          'NGINX Gateway Fabric manages two `Gateway` resources in `k8s/gateways-and-networkpolicies.yaml`: `lan-gateway` and `edge-gateway`. Both `NginxProxy` resources configure an OpenTelemetry exporter, and `ObservabilityPolicy/gateway-tracing` enables tracing on `aerial-lan-http-route` and `aerial-lan-http-redirect-route`. The manifests do not attach a tracing policy to `edge-gateway`.',
          '`lan-gateway` serves internal dashboards, documentation, and observability tools on the local network. `edge-gateway` exposes only authenticated webhook routes through a `ClusterIP` service behind the external tunnel.',
        ],
        diagram: {
          id: 'gateway-topology',
          caption:
            'Traffic isolation between `edge-gateway` webhook ingress, `lan-gateway` operator UIs, and `CoreDNS` `.aerial` service discovery.',
        },
        codeSnippets: [
          {
            language: 'yaml',
            caption: 'Gateway separation in k8s/gateways-and-networkpolicies.yaml',
            code: `apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: lan-gateway
  namespace: default
spec:
  gatewayClassName: nginx
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: edge-gateway
  namespace: default
spec:
  gatewayClassName: nginx`,
          },
        ],
        callout: {
          type: 'warning',
          title: 'Keep Observability LAN-Only',
          text: 'Attach log, metric, and trace dashboards only to `lan-gateway`. Never bind internal telemetry routes to `edge-gateway`.',
        },
      },
      {
        id: 'httproute-binding',
        title: 'HTTPRoute Binding and Path Routing',
        lead: 'Each service binds its path prefix explicitly to one parent Gateway.',
        paragraphs: [
          'Kubernetes `HTTPRoute` manifests attach to a single `parentRefs` entry by gateway name and listener `sectionName`. Both gateways set `allowedRoutes.namespaces.from: Same` to block cross-namespace route hijacking.',
          'Operators inspect active routes with standard Gateway API queries instead of editing monolithic NGINX configuration files.',
        ],
        codeSnippets: [
          {
            language: 'yaml',
            caption: 'Binding an HTTPRoute to lan-gateway',
            code: `apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: aerial-lan-http-redirect-route
  namespace: default
spec:
  parentRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: lan-gateway
      sectionName: http`,
          },
        ],
      },
      {
        id: 'coredns-service-discovery',
        title: 'CoreDNS Internal Service Discovery',
        lead: 'CoreDNS rewrite rules map short `.aerial` hostnames to Kubernetes cluster services.',
        paragraphs: [
          'The `coredns-custom` ConfigMap in `k8s/namespaces-and-coredns.yaml` rewrites `*.aerial` lookups to `*.default.svc.cluster.local.`. A dedicated rewrite maps `restate.aerial` to the `restate-green` namespace.',
          'Services call peers by stable `.aerial` names across namespaces. CoreDNS rewrites both the query name and the DNS answer so clients see consistent internal hostnames.',
        ],
        codeSnippets: [
          {
            language: 'text',
            caption: 'CoreDNS rewrite rules in k8s/namespaces-and-coredns.yaml',
            code: `rewrite stop {
    name regex restate\\.aerial\\.?$ restate.restate-green.svc.cluster.local.
    answer name (.*)\\.restate-green\\.svc\\.cluster\\.local\\.?$ restate.aerial.
}
rewrite stop {
    name regex (.*)\\.aerial\\.?$ {1}.default.svc.cluster.local.
    answer name (.*)\\.default\\.svc\\.cluster\\.local\\.?$ {1}.aerial.
}`,
          },
        ],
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
        categoryId: 'operations',
        pageId: 'observability',
        label: 'Observability (Metrics, Logs & Traces)',
        relation: 'how-to',
      },
      {
        categoryId: 'operations',
        pageId: 'multi-node-scaling',
        label: 'Multi-Node Scaling (cluster-overrides.yaml)',
        relation: 'how-to',
      },
    ],
  },
  {
    id: 'state-and-durability',
    title: 'PostgreSQL 19 & Restate Durable Execution',
    summary:
      'CloudNativePG PostgreSQL 19 with pgvector paired with Restate durable workflows and virtual objects.',
    sections: [
      {
        id: 'postgres-cnpg-storage',
        title: 'CloudNativePG PostgreSQL 19 and pgvector',
        lead: 'CloudNativePG manages the cluster database with TLS 1.3 client certificate authentication and `pgvector`.',
        paragraphs: [
          'The `Cluster/postgres-19` manifest in `k8s/operators-and-storage.yaml` provisions PostgreSQL 19 with logical WAL, native Prometheus metrics, and `pg_hba` client-certificate rules. Each service authenticates with its own database role.',
          'Services store relational records and semantic embeddings in PostgreSQL 19 using `pgvector`. Operators define all schema changes declaratively in `schema.sql` and block imperative DDL in application startup code.',
        ],
        bullets: [
          'Enforce TLS 1.3 with `ssl_min_protocol_version: TLSv1.3` on every database connection.',
          'Assign every table in `schema.sql` to one owning service.',
          'Exchange data across service boundaries through HTTP or MCP APIs instead of shared SQL queries.',
        ],
      },
      {
        id: 'restate-durable-workflows',
        title: 'Restate Durable Workflows and Virtual Objects',
        lead: 'Restate journals workflow steps so long-running turns, schedules, and builds survive pod restarts.',
        paragraphs: [
          'The Restate operator runs a `RestateCluster` in the `restate-green` namespace. Durable execution services register Restate workflows and virtual objects to track threads, dispatches, schedules, memory pipelines, and build DAGs.',
          'When a worker pod restarts mid-execution, Restate replays completed journaled steps and resumes from the last unfinished side effect. Virtual objects serialize concurrent updates per key without external distributed locks.',
        ],
        diagram: {
          id: 'restate-nats-flow',
          caption:
            'Durable execution flow linking stateless ingress, Restate virtual objects, NATS JetStream, and PostgreSQL 19.',
        },
        callout: {
          type: 'tip',
          title: 'Separate State Roles',
          text: 'Use Restate for durable execution state and in-flight retries. Use PostgreSQL 19 for queryable records, history, and vector search.',
        },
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
        categoryId: 'architecture',
        pageId: 'ingress-and-sessions',
        label: 'Stateless Ingress & Durable Sessions',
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
    id: 'event-backbone',
    title: 'NATS JetStream Event Backbone',
    summary:
      'Durable cluster streams, consumer reconciliation, and decoupled event-driven service communication.',
    sections: [
      {
        id: 'jetstream-streams',
        title: 'Durable Cluster Streams',
        lead: 'NATS JetStream persists domain events and background jobs across four core streams.',
        paragraphs: [
          'Services publish and consume messages through the shared `pkg/pubsub` package. Startup reconciliation provisions four core streams: `AERIAL_EVENTS`, `AERIAL_JOBS`, `AERIAL_COALESCED`, and `AERIAL_TRANSCRIPTS`. `pkg/pubsub/contracts.go` also declares `VISION_JOBS` as a stream name, though `EnsureCoreStreams` does not provision it.',
          'Publishers attach a `Nats-Msg-Id` header so JetStream deduplicates retried publishes. Consumers acknowledge, negatively acknowledge with delay, report progress on, or terminate messages through the `pubsub.Message` interface.',
        ],
        tables: [
          {
            caption: 'Core JetStream streams declared in pkg/pubsub/contracts.go',
            headers: ['Stream Name', 'Provisioned at Startup', 'Primary Role'],
            rows: [
              ['`AERIAL_EVENTS`', 'Yes (`EnsureCoreStreams`)', 'Domain lifecycle facts such as turn and pull request events.'],
              ['`AERIAL_JOBS`', 'Yes (`EnsureCoreStreams`)', 'Asynchronous background work-queue jobs.'],
              ['`AERIAL_COALESCED`', 'Yes (`EnsureCoreStreams`)', 'Coalesced event batches awaiting downstream processing.'],
              ['`AERIAL_TRANSCRIPTS`', 'Yes (`EnsureCoreStreams`)', 'Agent execution step and transcript ingestion events.'],
              ['`VISION_JOBS`', 'Declared only', 'Camera vision processing jobs declared in `pkg/pubsub/contracts.go`.'],
            ],
          },
        ],
        codeSnippets: [
          {
            language: 'go',
            caption: 'Core JetStream stream constants provisioned by EnsureCoreStreams',
            code: `const (
    StreamAerialEvents      = "AERIAL_EVENTS"
    StreamAerialJobs        = "AERIAL_JOBS"
    StreamAerialCoalesced   = "AERIAL_COALESCED"
    StreamAerialTranscripts = "AERIAL_TRANSCRIPTS"
)`,
          },
        ],
      },
      {
        id: 'startup-reconciliation',
        title: 'Programmatic Stream and Consumer Reconciliation',
        lead: 'Selected NATS-using services reconcile core JetStream streams and durable consumers during startup.',
        paragraphs: [
          'Selected NATS-using services call `Bus.EnsureCoreStreams(ctx)` when booting. This call creates missing core streams and raises retention limits on existing streams without reducing current `MaxAge` or `MaxBytes` values.',
          'Consumers register durable subscriptions via `Bus.Subscribe` or work-queue consumers via `Bus.ConsumeQueue`. Because reconciliation runs in code, cluster upgrades apply stream changes without manual NATS CLI steps.',
        ],
      },
      {
        id: 'decoupled-communication',
        title: 'Decoupled Event-Driven Communication',
        lead: 'Subject hierarchies isolate producers from downstream subscribers.',
        paragraphs: [
          'Producers emit structured facts on hierarchical subjects such as `aerial.turn.completed`, `aerial.pr.*`, and `aerial.transcripts.steps.*`. Downstream services subscribe only to the subject prefixes they own.',
          'JetStream buffers messages when a subscriber restarts or scales. This buffer keeps the stateless ingress service fast while background workers process transcripts, memory updates, and pull request events asynchronously.',
        ],
        callout: {
          type: 'note',
          title: 'Bounded Trace Cardinality',
          text: '`pubsub.SpanSubject` normalizes dynamic session and agent subjects into bounded wildcard patterns before recording OpenTelemetry spans.',
        },
      },
    ],
    relatedPages: [
      {
        categoryId: 'getting-started',
        pageId: 'closed-loop-thesis',
        label: 'Architecture & Closed-Loop Thesis',
        relation: 'tutorial',
      },
      {
        categoryId: 'operations',
        pageId: 'observability',
        label: 'Observability (Metrics, Logs & Traces)',
        relation: 'how-to',
      },
      {
        categoryId: 'operations',
        pageId: 'troubleshooting',
        label: 'Troubleshooting & Recovery',
        relation: 'how-to',
      },
    ],
  },
];
