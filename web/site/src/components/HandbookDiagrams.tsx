import { cn } from '@aerial/ui';
import type { HandbookDiagram, HandbookDiagramId } from '../data/handbook/types';
import { RichInlineText } from './HandbookRichText';

interface DiagramBox {
  readonly x: number;
  readonly y: number;
  readonly w: number;
  readonly h: number;
  readonly title: string;
  readonly subtitle: string;
  readonly accent?: 'accent' | 'ok' | 'info' | 'warn';
}

interface DiagramArrow {
  readonly x1: number;
  readonly y1: number;
  readonly x2: number;
  readonly y2: number;
  readonly label?: string;
}

interface DiagramSpec {
  readonly ariaLabel: string;
  readonly height: number;
  readonly boxes: readonly DiagramBox[];
  readonly arrows: readonly DiagramArrow[];
}

function strokeClassForAccent(accent?: DiagramBox['accent']): string {
  if (accent === 'ok') return 'stroke-ok';
  if (accent === 'info') return 'stroke-info';
  if (accent === 'warn') return 'stroke-warn';
  if (accent === 'accent') return 'stroke-accent';
  return 'stroke-border';
}

const DIAGRAM_SPECS: Record<HandbookDiagramId, DiagramSpec> = {
  'two-repo-gitops': {
    ariaLabel: 'Two-repository GitOps architecture showing engine and config repos syncing via Flux CD to Kubernetes',
    height: 210,
    boxes: [
      {
        x: 20,
        y: 22,
        w: 200,
        h: 68,
        title: 'Public Engine Repo',
        subtitle: 'Generic services & manifests',
        accent: 'accent',
      },
      {
        x: 20,
        y: 118,
        w: 200,
        h: 68,
        title: 'Private Config Repo',
        subtitle: 'Persona, rules & overlays',
        accent: 'info',
      },
      {
        x: 280,
        y: 70,
        w: 190,
        h: 68,
        title: 'Flux CD + git-sync',
        subtitle: 'Declarative reconciliation',
        accent: 'warn',
      },
      {
        x: 530,
        y: 70,
        w: 210,
        h: 68,
        title: 'k3s Cluster Workloads',
        subtitle: 'Read-only mounts (:ro)',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 220, y1: 56, x2: 280, y2: 96 },
      { x1: 220, y1: 152, x2: 280, y2: 112 },
      { x1: 470, y1: 104, x2: 530, y2: 104, label: 'Reconcile' },
    ],
  },
  'gateway-topology': {
    ariaLabel: 'Gateway routing topology showing external edge gateway, LAN gateway, CoreDNS, and internal services',
    height: 210,
    boxes: [
      {
        x: 20,
        y: 22,
        w: 185,
        h: 68,
        title: 'Edge Gateway',
        subtitle: 'Webhooks & tunnel ingress',
        accent: 'warn',
      },
      {
        x: 20,
        y: 118,
        w: 185,
        h: 68,
        title: 'LAN Gateway',
        subtitle: 'Console, docs & metrics UI',
        accent: 'info',
      },
      {
        x: 270,
        y: 70,
        w: 195,
        h: 68,
        title: 'CoreDNS (*.aerial)',
        subtitle: 'Internal service discovery',
        accent: 'accent',
      },
      {
        x: 530,
        y: 70,
        w: 210,
        h: 68,
        title: 'Cluster Services',
        subtitle: 'HTTP & MCP endpoints',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 205, y1: 56, x2: 270, y2: 96 },
      { x1: 205, y1: 152, x2: 270, y2: 112 },
      { x1: 465, y1: 104, x2: 530, y2: 104, label: 'HTTPRoute' },
    ],
  },
  'restate-nats-flow': {
    ariaLabel: 'Durable execution flow from ingress events through NATS JetStream and Restate workflows to workers',
    height: 160,
    boxes: [
      {
        x: 20,
        y: 46,
        w: 150,
        h: 68,
        title: 'Ingress Event',
        subtitle: 'Chat, webhook, cron',
        accent: 'info',
      },
      {
        x: 210,
        y: 46,
        w: 160,
        h: 68,
        title: 'NATS JetStream',
        subtitle: 'Durable event streams',
        accent: 'warn',
      },
      {
        x: 410,
        y: 46,
        w: 160,
        h: 68,
        title: 'Restate Engine',
        subtitle: 'Journaled virtual objects',
        accent: 'accent',
      },
      {
        x: 610,
        y: 46,
        w: 130,
        h: 68,
        title: 'Workers & DB',
        subtitle: 'Idempotent replay',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 170, y1: 80, x2: 210, y2: 80 },
      { x1: 370, y1: 80, x2: 410, y2: 80 },
      { x1: 570, y1: 80, x2: 610, y2: 80 },
    ],
  },
  'factory-pipeline': {
    ariaLabel: 'Autonomous software factory pipeline from specification and scratch branch through verification, review, and GitOps deploy',
    height: 160,
    boxes: [
      {
        x: 20,
        y: 46,
        w: 150,
        h: 68,
        title: '1. Scratch Branch',
        subtitle: 'Isolated git clone',
        accent: 'info',
      },
      {
        x: 210,
        y: 46,
        w: 155,
        h: 68,
        title: '2. Local Verify',
        subtitle: 'Bazel & verify.sh',
        accent: 'accent',
      },
      {
        x: 405,
        y: 46,
        w: 155,
        h: 68,
        title: '3. CI & Review',
        subtitle: 'Automated PR gates',
        accent: 'warn',
      },
      {
        x: 600,
        y: 46,
        w: 140,
        h: 68,
        title: '4. Flux Deploy',
        subtitle: 'Auto-merge & sync',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 170, y1: 80, x2: 210, y2: 80 },
      { x1: 365, y1: 80, x2: 405, y2: 80 },
      { x1: 560, y1: 80, x2: 600, y2: 80 },
    ],
  },
  'cognitive-memory': {
    ariaLabel: 'Cognitive memory pipeline from conversation turn through fact extraction, PostgreSQL pgvector storage, and recall',
    height: 160,
    boxes: [
      {
        x: 20,
        y: 46,
        w: 150,
        h: 68,
        title: 'Session Turn',
        subtitle: 'Transcript & context',
        accent: 'info',
      },
      {
        x: 210,
        y: 46,
        w: 155,
        h: 68,
        title: 'Fact Extraction',
        subtitle: 'Embeddings & scoring',
        accent: 'accent',
      },
      {
        x: 405,
        y: 46,
        w: 160,
        h: 68,
        title: 'PostgreSQL 19',
        subtitle: 'pgvector + FTS hybrid',
        accent: 'warn',
      },
      {
        x: 605,
        y: 46,
        w: 135,
        h: 68,
        title: 'Context Recall',
        subtitle: 'Dreaming & retrieval',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 170, y1: 80, x2: 210, y2: 80 },
      { x1: 365, y1: 80, x2: 405, y2: 80 },
      { x1: 565, y1: 80, x2: 605, y2: 80 },
    ],
  },
  'security-boundaries': {
    ariaLabel: 'Security boundaries showing admin authorization, Infisical secret injection, and read-only container isolation',
    height: 210,
    boxes: [
      {
        x: 20,
        y: 22,
        w: 200,
        h: 68,
        title: 'User & Channel Gate',
        subtitle: 'Admin allowlist & RBAC',
        accent: 'warn',
      },
      {
        x: 20,
        y: 118,
        w: 200,
        h: 68,
        title: 'Infisical + ESO',
        subtitle: 'Scoped per-service secrets',
        accent: 'info',
      },
      {
        x: 280,
        y: 70,
        w: 195,
        h: 68,
        title: 'Log & Token Redactor',
        subtitle: 'Zero plaintext on disk',
        accent: 'accent',
      },
      {
        x: 535,
        y: 70,
        w: 205,
        h: 68,
        title: 'Hardened Pods',
        subtitle: 'Non-root & read-only rootfs',
        accent: 'ok',
      },
    ],
    arrows: [
      { x1: 220, y1: 56, x2: 280, y2: 96 },
      { x1: 220, y1: 152, x2: 280, y2: 112 },
      { x1: 475, y1: 104, x2: 535, y2: 104, label: 'Enforce' },
    ],
  },
};

export interface HandbookDiagramViewProps {
  readonly diagram: HandbookDiagram;
}

export function HandbookDiagramView({ diagram }: HandbookDiagramViewProps) {
  const spec = DIAGRAM_SPECS[diagram.id];
  const markerId = `arrow-${diagram.id}`;

  return (
    <figure
      className="my-6 rounded-lg border border-border bg-canvas p-4"
      data-testid={`diagram-${diagram.id}`}
    >
      <svg
        className="block h-auto w-full"
        viewBox={`0 0 760 ${spec.height}`}
        role="img"
        aria-label={spec.ariaLabel}
      >
        <title>{spec.ariaLabel}</title>
        <defs>
          <marker
            id={markerId}
            viewBox="0 0 10 10"
            refX="8"
            refY="5"
            markerWidth="6"
            markerHeight="6"
            orient="auto-start-reverse"
          >
            <path d="M 0 1 L 10 5 L 0 9 z" className="fill-ink-muted" />
          </marker>
        </defs>

        {spec.arrows.map((arrow, idx) => (
          <g key={`arrow-${idx}`}>
            <line
              x1={arrow.x1}
              y1={arrow.y1}
              x2={arrow.x2}
              y2={arrow.y2}
              className="stroke-ink-muted"
              strokeWidth="1.75"
              markerEnd={`url(#${markerId})`}
            />
            {arrow.label && (
              <text
                x={(arrow.x1 + arrow.x2) / 2}
                y={(arrow.y1 + arrow.y2) / 2 - 8}
                textAnchor="middle"
                className="fill-ink-muted"
                fontSize="11"
                fontWeight="600"
              >
                {arrow.label}
              </text>
            )}
          </g>
        ))}

        {spec.boxes.map((box, idx) => (
          <g key={`box-${idx}`}>
            <rect
              x={box.x}
              y={box.y}
              width={box.w}
              height={box.h}
              rx="10"
              className={cn('fill-surface-elevated', strokeClassForAccent(box.accent))}
              strokeWidth="1.75"
            />
            <text
              x={box.x + box.w / 2}
              y={box.y + 28}
              textAnchor="middle"
              className="fill-ink"
              fontSize="13"
              fontWeight="700"
            >
              {box.title}
            </text>
            <text
              x={box.x + box.w / 2}
              y={box.y + 48}
              textAnchor="middle"
              className="fill-ink-muted"
              fontSize="11"
            >
              {box.subtitle}
            </text>
          </g>
        ))}
      </svg>
      {diagram.caption && (
        <figcaption className="mt-3 text-center text-[0.8125rem] text-ink-muted">
          <RichInlineText text={diagram.caption} />
        </figcaption>
      )}
    </figure>
  );
}
