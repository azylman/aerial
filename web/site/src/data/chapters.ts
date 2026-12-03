export interface CodeSnippet {
  readonly language?: string;
  readonly code: string;
  readonly caption?: string;
}

export interface ChapterCallout {
  readonly type: 'note' | 'tip' | 'warning' | 'important';
  readonly title: string;
  readonly text: string;
}

export interface HandbookSubsection {
  readonly id: string;
  readonly title: string;
  readonly lead?: string;
  readonly paragraphs: readonly string[];
  readonly bullets?: readonly string[];
  readonly codeSnippets?: readonly CodeSnippet[];
  readonly callout?: ChapterCallout;
}

export interface HandbookPage {
  readonly id: string;
  readonly title: string;
  readonly summary: string;
  readonly sections: readonly HandbookSubsection[];
}

export interface HandbookCategory {
  readonly id: string;
  readonly number: number;
  readonly title: string;
  readonly summary: string;
  readonly pages: readonly HandbookPage[];
}

export interface FlatHandbookPage {
  readonly category: HandbookCategory;
  readonly page: HandbookPage;
}

function skeletonPage(id: string, title: string, summary: string): HandbookPage {
  return {
    id,
    title,
    summary,
    sections: [
      {
        id,
        title,
        paragraphs: ['Coming soon.'],
      },
    ],
  };
}

export const HANDBOOK_CATEGORIES: readonly HandbookCategory[] = [
  {
    id: 'overview',
    number: 1,
    title: 'Overview',
    summary: 'The closed-loop autonomous platform thesis and decoupled two-repository GitOps philosophy.',
    pages: [
      skeletonPage(
        'closed-loop-thesis',
        'Architecture & Closed-Loop Thesis',
        'How Aerial unifies a self-hosted application platform, autonomous software factory, and multimodal AI agent into one closed loop.'
      ),
      skeletonPage(
        'two-repo-gitops',
        'Two-Repo GitOps Philosophy',
        'Separating the generic open-source engine repository from private user configuration, rules, and cluster manifests.'
      ),
    ],
  },
  {
    id: 'getting-started',
    number: 2,
    title: 'Getting Started',
    summary: 'Bootstrap a single-node k3s cluster, wire Infisical secrets, configure config.yaml, and complete your first hour.',
    pages: [
      skeletonPage(
        'cluster-bootstrap',
        'Prerequisites & Cluster Bootstrap',
        'Hardware prerequisites, single-node k3s installation, and initial Flux CD reconciliation.'
      ),
      skeletonPage(
        'secrets-and-auth',
        'Infisical Secrets & CLI Auth',
        'Provisioning Infisical machine identities, External Secrets syncing, and authenticating agent CLIs.'
      ),
      skeletonPage(
        'configuration',
        'Configuration Reference (config.yaml)',
        'Declarative service settings, model selection, channel wake modes, and MCP server registration.'
      ),
      skeletonPage(
        'first-hour',
        'First-Hour Walkthrough',
        'Verifying cluster health, sending your first Discord turn, and shipping your first automated pull request.'
      ),
    ],
  },
  {
    id: 'application-platform',
    number: 3,
    title: 'Application Platform',
    summary: 'Gateway routing, PostgreSQL 19 with pgvector, Restate durable execution, NATS JetStream, and full-stack observability.',
    pages: [
      skeletonPage(
        'gateway-routing',
        'Gateway Routing & Service Discovery',
        'NGINX Gateway Fabric routing, CoreDNS internal resolution, and LAN versus edge ingress separation.'
      ),
      skeletonPage(
        'state-and-durability',
        'PostgreSQL 19 & Restate Durable Execution',
        'CloudNativePG PostgreSQL 19 with pgvector paired with Restate durable workflows and virtual objects.'
      ),
      skeletonPage(
        'event-backbone',
        'NATS JetStream Event Backbone',
        'Durable cluster streams, consumer reconciliation, and decoupled event-driven service communication.'
      ),
      skeletonPage(
        'observability',
        'Observability (Metrics, Logs & Traces)',
        'Unified telemetry with VictoriaMetrics, VictoriaLogs, VictoriaTraces, OpenTelemetry, and Grafana.'
      ),
    ],
  },
  {
    id: 'software-factory',
    number: 4,
    title: 'Software Factory',
    summary: 'Shared task graphs, tiered complexity reviews, multi-PR cross-repo orchestration, and declarative CI/CD.',
    pages: [
      skeletonPage(
        'task-graph',
        'Shared Task Graph & DAG Queue',
        'Dependency-aware backlog tracking, ready queues, and semantic task search backed by Vikunja.'
      ),
      skeletonPage(
        'tiered-review',
        'Tiered Complexity & Code Review Panel',
        'Routing changes across Tiers 0 to 3 with automated multi-agent plan and diff review panels.'
      ),
      skeletonPage(
        'multi-pr-orchestration',
        'Multi-PR Cross-Repo Orchestration',
        'Coordinating ordered multi-chunk builds across engine, configuration, and sidecar repositories.'
      ),
      skeletonPage(
        'ci-cd-gitops',
        'Declarative Migrations, CI & GitOps Deploy',
        'Declarative Atlas schema migrations, GitHub Actions verification, and push-triggered Flux CD rollouts.'
      ),
    ],
  },
  {
    id: 'multimodal-agent',
    number: 5,
    title: 'Multimodal AI Agent',
    summary: 'Stateless ingress, durable agent sessions, multi-engine CLI hot-swapping, hybrid memory, and multimodal I/O.',
    pages: [
      skeletonPage(
        'ingress-and-sessions',
        'Stateless Ingress & Durable Sessions',
        'Handling Discord, voice, and prompt ingress with crash-resilient Restate thread and dispatch sessions.'
      ),
      skeletonPage(
        'multi-engine-cli',
        'Multi-Engine CLI & Hot-Swapping',
        'Running and switching between CLI coding engines dynamically without losing conversation continuity.'
      ),
      skeletonPage(
        'cognitive-memory',
        'Hybrid RRF Memory & Dreaming',
        'Reciprocal Rank Fusion semantic recall, memory reinforcement, and periodic dreaming consolidation.'
      ),
      skeletonPage(
        'multimodal-io',
        'Scheduling, Voice, Phone & Browser',
        'Persistent cron and event watches, local CUDA speech synthesis and recognition, PSTN calls, and browser automation.'
      ),
    ],
  },
  {
    id: 'security',
    number: 6,
    title: 'Security & Guardrails',
    summary: 'Read-only mounts, fail-closed GitHub push proxy, multi-layer secret redaction, pre-tool hooks, and RBAC.',
    pages: [
      skeletonPage(
        'read-only-workspaces',
        'Read-Only Mounts & Scratch Workspaces',
        'Enforcing immutable mounted repositories and isolating all mutations inside ephemeral scratch clones.'
      ),
      skeletonPage(
        'github-push-proxy',
        'Loopback GitHub Egress & Git Push Proxy',
        'Scanning outbound pushes for leaked credentials and mediating GitHub API access over loopback.'
      ),
      skeletonPage(
        'secret-redaction',
        'Secret Scrubbing & Telemetry Redaction',
        'Stripping sensitive tokens from child environments, logs, GitOps output, and OpenTelemetry spans.'
      ),
      skeletonPage(
        'hook-guard-rbac',
        'Pre-Tool hook-guard & Admin RBAC',
        'Compiled Go pre-tool interception combined with multi-user admin privilege boundary enforcement.'
      ),
    ],
  },
  {
    id: 'customization',
    number: 7,
    title: 'Customization & Reference',
    summary: 'Authoring SKILL.md runbooks, evolving skills with RRSI, registering MCP servers and webhooks, and CLI references.',
    pages: [
      skeletonPage(
        'authoring-skills',
        'Authoring SKILL.md Runbooks',
        'Structuring progressive-disclosure skills, references, and domain workflows in your config repository.'
      ),
      skeletonPage(
        'rrsi-skill-evolution',
        'Evolving Skills with RRSI',
        'Benchmarking, mutating, and promoting higher-performing agent skills through closed-loop evaluation.'
      ),
      skeletonPage(
        'mcp-and-webhooks',
        'Custom MCP Servers & Channel Webhooks',
        'Connecting Streamable HTTP MCP servers and configuring on_wake, pre_turn, and post_turn hooks.'
      ),
      skeletonPage(
        'tools-cli-reference',
        'Built-in Tools, MCPs & CLI Reference',
        'Complete reference for built-in agent tools, standard MCP capabilities, and repository helper scripts.'
      ),
    ],
  },
  {
    id: 'operations',
    number: 8,
    title: 'Day-2 Operations',
    summary: 'Scaling across heterogeneous nodes, running upgrades and backups with LKGC fallback, and troubleshooting.',
    pages: [
      skeletonPage(
        'multi-node-scaling',
        'Multi-Node Scaling (cluster-overrides.yaml)',
        'Expanding from a single node to dedicated storage, GPU compute, and kiosk nodes via declarative overrides.'
      ),
      skeletonPage(
        'upgrades-backups-lkgc',
        'Upgrades, Backups & LKGC Fallback',
        'Safe rolling upgrades, PostgreSQL backup strategies, and Last Known Good Configuration recovery.'
      ),
      skeletonPage(
        'troubleshooting',
        'Troubleshooting & Recovery',
        'Diagnosing failed turns, stalled reconciliations, and service degradations with logs, metrics, and traces.'
      ),
    ],
  },
];

/**
 * Flattens all handbook categories into a single ordered list of pages for linear pagination.
 */
export function flattenHandbookPages(
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): readonly FlatHandbookPage[] {
  const flat: FlatHandbookPage[] = [];
  for (const category of categories) {
    for (const page of category.pages) {
      flat.push({ category, page });
    }
  }
  return flat;
}

/**
 * Resolves a categoryId and optional pageId to a valid category/page pair,
 * falling back to the category's first page or the very first page in the handbook.
 */
export function resolveHandbookRoute(
  categoryId?: string,
  pageId?: string,
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): FlatHandbookPage {
  const matchedCategory =
    (categoryId ? categories.find((cat) => cat.id === categoryId) : undefined) ?? categories[0]!;
  const matchedPage =
    (pageId ? matchedCategory.pages.find((p) => p.id === pageId) : undefined) ??
    matchedCategory.pages[0]!;
  return { category: matchedCategory, page: matchedPage };
}

/**
 * Resolves a section or page ID to its containing categoryId and pageId.
 */
export function findPageBySection(
  sectionId: string,
  categories: readonly HandbookCategory[] = HANDBOOK_CATEGORIES
): { readonly categoryId: string; readonly pageId: string } | undefined {
  const target = sectionId.toLowerCase();
  for (const category of categories) {
    for (const page of category.pages) {
      if (
        page.id.toLowerCase() === target ||
        page.sections.some((sec) => sec.id.toLowerCase() === target)
      ) {
        return { categoryId: category.id, pageId: page.id };
      }
    }
  }
  return undefined;
}

function subsectionMatches(sec: HandbookSubsection, q: string): boolean {
  if (sec.title.toLowerCase().includes(q)) return true;
  if (sec.lead && sec.lead.toLowerCase().includes(q)) return true;
  if (sec.paragraphs.some((p) => p.toLowerCase().includes(q))) return true;
  if (sec.bullets && sec.bullets.some((b) => b.toLowerCase().includes(q))) return true;
  if (
    sec.codeSnippets &&
    sec.codeSnippets.some(
      (c) =>
        c.code.toLowerCase().includes(q) || (c.caption && c.caption.toLowerCase().includes(q))
    )
  ) {
    return true;
  }
  if (
    sec.callout &&
    (sec.callout.title.toLowerCase().includes(q) || sec.callout.text.toLowerCase().includes(q))
  ) {
    return true;
  }
  return false;
}

/**
 * Filter categories, pages, and subsections based on a client-side search query.
 * Matches category title, summary, or number; page title or summary; or subsection contents.
 */
export function filterCategories(
  categories: readonly HandbookCategory[],
  query: string
): readonly HandbookCategory[] {
  const q = query.trim().toLowerCase();
  if (!q) {
    return categories;
  }

  const categoryNumMatch = q.match(/^(?:category|cat\.?|chapter|ch\.?)\s*(\d+)$/i);
  const targetCategoryNumber = categoryNumMatch ? parseInt(categoryNumMatch[1]!, 10) : null;

  return categories
    .map((category) => {
      const categoryMatch =
        category.title.toLowerCase().includes(q) ||
        category.summary.toLowerCase().includes(q) ||
        (targetCategoryNumber !== null && category.number === targetCategoryNumber);

      if (categoryMatch) {
        return category;
      }

      const matchingPages = category.pages
        .map((page) => {
          if (
            page.title.toLowerCase().includes(q) ||
            page.summary.toLowerCase().includes(q)
          ) {
            return page;
          }

          const matchingSections = page.sections.filter((sec) => subsectionMatches(sec, q));
          if (matchingSections.length > 0) {
            return {
              ...page,
              sections: matchingSections,
            };
          }

          return null;
        })
        .filter((p): p is HandbookPage => p !== null);

      if (matchingPages.length > 0) {
        return {
          ...category,
          pages: matchingPages,
        };
      }

      return null;
    })
    .filter((cat): cat is HandbookCategory => cat !== null);
}
