import type { ReactNode } from 'react';
import { Badge, Card, cn } from '@aerial/ui';

export interface TechStackLayer {
  id: string;
  title: string;
  summary: string;
  items: readonly string[];
  featured?: boolean;
}

export const TECH_STACK_LAYERS: readonly TechStackLayer[] = [
  {
    id: 'application-ui',
    title: 'Application & UI',
    summary: 'Compiled Go core services and CLI, React web dashboards, and a native desktop app wrapping the local VM.',
    items: ['Go', 'React', 'TypeScript', 'Vite', 'Wails v3'],
    featured: true,
  },
  {
    id: 'cluster-delivery',
    title: 'Cluster & Delivery',
    summary: 'Declarative Kubernetes runtime, LAN/edge ingress, zero-port tunnels, GitOps sync, and desktop VMs.',
    items: ['k3s', 'NGINX Gateway Fabric', 'Tailscale Funnel', 'Flux', 'git-sync', 'Lima / WSL2'],
  },
  {
    id: 'state-messaging',
    title: 'State & Messaging',
    summary: 'Relational + vector storage, declarative migrations, durable workflows, and event streams.',
    items: ['CloudNativePG (Postgres 19)', 'pgvector', 'Atlas', 'Restate', 'NATS JetStream'],
  },
  {
    id: 'software-factory-ci',
    title: 'Software Factory & CI',
    summary: 'Dependency-aware task graphs, remote-cached builds, automated PR verification, and independent diff review.',
    items: ['Vikunja', 'Bazel', 'GitHub Actions', 'roborev'],
  },
  {
    id: 'secrets-isolation',
    title: 'Secrets & Isolation',
    summary: 'In-memory credential syncing, per-agent cluster identity, and network boundaries.',
    items: ['Infisical', 'CNCF External Secrets Operator', 'Kubernetes (RBAC, NetworkPolicies)'],
  },
  {
    id: 'observability',
    title: 'Observability',
    summary: 'Unified metrics, logs, distributed traces, and dashboards for Aerial and your own apps.',
    items: ['VictoriaMetrics', 'VictoriaLogs', 'VictoriaTraces', 'OpenTelemetry', 'Fluent Bit', 'Perses'],
  },
  {
    id: 'agent-tools',
    title: 'Agent Tools',
    summary: 'Sandboxed headless Chromium with live view, real-time phone and SMS, one-time virtual cards, and agent credential handoff.',
    items: ['Kernel', 'Twilio + Gemini Live', 'Stripe Link', '1Password CLI'],
  },
];

const TECH_STACK_ICONS: Readonly<Record<string, ReactNode>> = {
  'application-ui': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polygon points="12 2 2 7 12 12 22 7 12 2" />
      <polyline points="2 17 12 22 22 17" />
      <polyline points="2 12 12 17 22 12" />
    </svg>
  ),
  'cluster-delivery': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="2" y="3" width="20" height="7" rx="2" />
      <rect x="2" y="14" width="20" height="7" rx="2" />
      <line x1="6" y1="6.5" x2="6.01" y2="6.5" />
      <line x1="6" y1="17.5" x2="6.01" y2="17.5" />
    </svg>
  ),
  'state-messaging': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <ellipse cx="12" cy="5" rx="9" ry="3" />
      <path d="M21 12c0 1.66-4 3-9 3s-9-1.34-9-3" />
      <path d="M3 5v14c0 1.66 4 3 9 3s9-1.34 9-3V5" />
    </svg>
  ),
  'software-factory-ci': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="16 18 22 12 16 6" />
      <polyline points="8 6 2 12 8 18" />
    </svg>
  ),
  'secrets-isolation': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
    </svg>
  ),
  observability: (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="22 12 18 12 15 21 9 3 6 12 2 12" />
    </svg>
  ),
  'agent-tools': (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="2" y="4" width="20" height="16" rx="2" />
      <line x1="2" y1="10" x2="22" y2="10" />
      <line x1="6" y1="7" x2="6.01" y2="7" />
      <line x1="10" y1="7" x2="10.01" y2="7" />
    </svg>
  ),
};

export function TechStackSection() {
  return (
    <div className="flex flex-col gap-7" data-testid="tech-stack-section">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Under the Hood · Tech Stack
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Built on Proven Open-Source Infrastructure
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Rather than reinventing databases, queues, or deployment scripts inside a fragile wrapper, Aerial glues
          together battle-tested self-hosted components—and exposes the same stack to the apps it builds for you.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-[1.15rem] min-[641px]:grid-cols-2 min-[1025px]:grid-cols-3">
        {TECH_STACK_LAYERS.map((layer) => (
          <Card
            key={layer.id}
            variant="glass"
            size="md"
            role="article"
            className={cn(
              'gap-3 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md transition-[border-color,background-color] duration-150 ease-out hover:border-accent/55',
              layer.featured && 'col-span-full',
            )}
            data-testid={`tech-stack-card-${layer.id}`}
          >
            <div className="flex items-center gap-[0.7rem]">
              <span
                className="inline-flex size-[34px] shrink-0 items-center justify-center rounded-lg border border-accent/35 bg-accent/12 text-accent"
                aria-hidden="true"
              >
                {TECH_STACK_ICONS[layer.id]}
              </span>
              <h3 className="text-base font-extrabold leading-[1.25] text-ink">{layer.title}</h3>
            </div>
            <p className="m-0 text-[0.84rem] leading-[1.45] text-ink-muted">{layer.summary}</p>
            <ul className="m-0 flex list-none flex-wrap gap-[0.4rem] p-0" aria-label={`${layer.title} technologies`}>
              {layer.items.map((item) => (
                <li key={item}>
                  <Badge
                    tone="accent"
                    size="sm"
                    className="rounded-[0.4rem] border-accent/28 bg-accent/10 px-[0.52rem] py-[0.22rem] font-mono text-xs font-semibold leading-[1.3] text-ink dark:bg-accent/10"
                  >
                    {item}
                  </Badge>
                </li>
              ))}
            </ul>
          </Card>
        ))}
      </div>
    </div>
  );
}
