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

export interface ChapterSection {
  readonly id: string;
  readonly title: string;
  readonly lead?: string;
  readonly paragraphs: readonly string[];
  readonly bullets?: readonly string[];
  readonly codeSnippets?: readonly CodeSnippet[];
  readonly callout?: ChapterCallout;
}

export interface HandbookChapter {
  readonly id: string;
  readonly number: number;
  readonly title: string;
  readonly summary: string;
  readonly sections: readonly ChapterSection[];
}

export const HANDBOOK_CHAPTERS: readonly HandbookChapter[] = [
  {
    id: 'overview',
    number: 1,
    title: 'Overview & Why Aerial',
    summary:
      'The closed-loop thesis, real-world autonomous workflows, glass-box operations, and architecture philosophy.',
    sections: [
      {
        id: 'closed-loop-thesis',
        title: 'The Closed-Loop Thesis',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'autonomous-workflows',
        title: 'Real-World Autonomous Workflows',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'glass-box-operations',
        title: 'Glass-Box Operations & Observability',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'architecture-philosophy',
        title: 'Architecture Philosophy & Decoupled Repositories',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'getting-started',
    number: 2,
    title: 'Getting Started & Two-Repo GitOps',
    summary:
      'Single-node k3s bootstrap, repository decoupling, Infisical secret management, agent CLI verification, and multi-node hardware scaling.',
    sections: [
      {
        id: 'k3s-bootstrap',
        title: 'Prerequisites & Single-Node k3s Bootstrap',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'two-repo-gitops',
        title: 'The Two-Repo GitOps Architecture',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'infisical-secrets',
        title: 'Infisical Machine Identity & Secret Bootstrap',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'cli-auth-verify',
        title: 'Agent CLI Authentication & Rollout Verification',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'multi-node-scaling',
        title: 'Scaling to Multi-Node via cluster-overrides.yaml',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'application-platform',
    number: 3,
    title: 'The Self-Hosted Application Platform',
    summary:
      'Gateway routing, CoreDNS service discovery, CloudNativePG PostgreSQL with vector search, Restate durable execution, NATS streaming, and unified telemetry.',
    sections: [
      {
        id: 'ingress-mesh',
        title: 'NGINX Gateway Fabric & CoreDNS Service Mesh',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'state-persistence',
        title: 'CloudNativePG PostgreSQL 19 & Restate Durable Execution',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'event-streaming',
        title: 'NATS JetStream Distributed Event Backbone',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'observability-stack',
        title: 'VictoriaMetrics, VictoriaLogs & OpenTelemetry Tracing',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'software-factory',
    number: 4,
    title: 'The Autonomous Software Factory',
    summary:
      'Task graphs in Vikunja, tiered complexity, multi-agent review panels, Restate multi-PR DAG orchestration, GitHub Actions CI, Ariga Atlas declarative migrations, and event-driven push GitOps.',
    sections: [
      {
        id: 'docket-queue',
        title: 'Vikunja Task Graph & DAG Ready Queue',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'tiered-complexity',
        title: 'Tiered Complexity & Multi-Agent Review Panel',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'vanadis-orchestration',
        title: 'Restate Multi-PR Cross-Repository Orchestration',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'ci-cd-gitops',
        title: 'Declarative Migrations, GitHub Actions CI & Event-Driven GitOps',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'multimodal-agent',
    number: 5,
    title: 'The Multimodal AI Agent',
    summary:
      'Stateless HTTP ingress, durable Restate sessions, multi-engine CLI execution, hybrid RRF memory with reinforcement and dreaming, persistent scheduling, voice, telephony, and browser automation.',
    sections: [
      {
        id: 'stateless-ingress',
        title: 'Stateless HTTP Ingress & Durable Restate Sessions',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'multi-engine-cli',
        title: 'Multi-Engine CLI Orchestration & Hot-Swapping',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'cognitive-memory',
        title: 'Hybrid RRF Memory, Dreaming & Skill Synthesis',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'multimodal-io',
        title: 'Persistent Scheduling, Discord, Voice, PSTN & Browser Automation',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'security-guardrails',
    number: 6,
    title: 'Security & Defense-in-Depth Guardrails',
    summary:
      'Loopback GitHub egress and fail-closed git push scanning, read-only repository protection, child-process secret scrubbing, compiled Go hook-guard interceptors, telemetry redaction, and administrator privilege enforcement.',
    sections: [
      {
        id: 'filesystem-immutability',
        title: 'Repository Integrity & Ephemeral Scratch Workspaces',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'github-push-proxy',
        title: 'Loopback GitHub Egress & Fail-Closed Git Push Proxy',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'credential-sanitization',
        title: 'Zero Plaintext Tokens & Multi-Layer Redaction',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'hook-guard',
        title: 'Compiled Go hook-guard Pre-Tool Interception',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'rbac-privilege',
        title: 'Admin RBAC & Privilege Boundary Enforcement',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
  {
    id: 'customization-day2',
    number: 7,
    title: 'Customization & Day-2 Operations',
    summary:
      'Authoring skill runbooks, registering Streamable HTTP MCP servers, configuring channel lifecycle webhooks, and integrating homelab workloads.',
    sections: [
      {
        id: 'authoring-skills',
        title: 'Authoring Progressive Disclosure SKILL.md Runbooks',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'mcp-servers',
        title: 'Registering Streamable HTTP MCP Servers',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'channel-webhooks',
        title: 'Channel Lifecycle Webhooks (on_wake, pre_turn, post_turn)',
        paragraphs: ['Coming soon.'],
      },
      {
        id: 'homelab-workloads',
        title: 'Integrating External APIs & Custom Homelab Workloads',
        paragraphs: ['Coming soon.'],
      },
    ],
  },
];

/**
 * Filter chapters and sections based on a client-side search query.
 * Matches chapter title, summary, number, or section contents (title, lead, paragraphs, bullets, code, callout).
 * Returns matching chapters with filtered sections if matched at section level,
 * or full chapters if matched at chapter level.
 */
export function filterChapters(
  chapters: readonly HandbookChapter[],
  query: string
): readonly HandbookChapter[] {
  const q = query.trim().toLowerCase();
  if (!q) {
    return chapters;
  }

  const chapterNumMatch = q.match(/^(?:chapter|ch\.?)\s*(\d+)$/i);
  const targetChapterNumber = chapterNumMatch ? parseInt(chapterNumMatch[1]!, 10) : null;

  return chapters
    .map((chapter) => {
      const titleMatch = chapter.title.toLowerCase().includes(q);
      const summaryMatch = chapter.summary.toLowerCase().includes(q);
      const numberMatch =
        targetChapterNumber !== null && chapter.number === targetChapterNumber;

      const matchingSections = chapter.sections.filter((sec) => {
        if (sec.title.toLowerCase().includes(q)) return true;
        if (sec.lead && sec.lead.toLowerCase().includes(q)) return true;
        if (sec.paragraphs.some((p) => p.toLowerCase().includes(q))) return true;
        if (sec.bullets && sec.bullets.some((b) => b.toLowerCase().includes(q))) return true;
        if (
          sec.codeSnippets &&
          sec.codeSnippets.some(
            (c) =>
              c.code.toLowerCase().includes(q) ||
              (c.caption && c.caption.toLowerCase().includes(q))
          )
        ) {
          return true;
        }
        if (
          sec.callout &&
          (sec.callout.title.toLowerCase().includes(q) ||
            sec.callout.text.toLowerCase().includes(q))
        ) {
          return true;
        }
        return false;
      });

      if (titleMatch || summaryMatch || numberMatch) {
        return chapter;
      }

      if (matchingSections.length > 0) {
        return {
          ...chapter,
          sections: matchingSections,
        };
      }

      return null;
    })
    .filter((ch): ch is HandbookChapter => ch !== null);
}

/**
 * Resolves a section ID to its containing chapter ID.
 */
export function findChapterForSection(sectionId: string): string | undefined {
  const sId = sectionId.toLowerCase();
  for (const ch of HANDBOOK_CHAPTERS) {
    if (ch.sections.some((s) => s.id.toLowerCase() === sId)) {
      return ch.id;
    }
  }
  return undefined;
}
