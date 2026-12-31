import type { ReactNode } from 'react';
import { Badge, Card, Icon, IconBadge, cn } from '@aerial/ui';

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
  'application-ui': <Icon name="layers" size={18} />,
  'cluster-delivery': <Icon name="server" size={18} />,
  'state-messaging': <Icon name="database" size={18} />,
  'software-factory-ci': <Icon name="code" size={18} />,
  'secrets-isolation': <Icon name="shield" size={18} />,
  observability: <Icon name="pulse" size={18} />,
  'agent-tools': <Icon name="terminal" size={18} />,
};

export function TechStackSection() {
  return (
    <div className="flex flex-col gap-7" data-testid="tech-stack-section">
      <div>
        <div className="mb-2 text-sm font-bold uppercase tracking-widest text-accent">
          Under the Hood · Tech Stack
        </div>
        <h2 className="mb-3 text-2xl sm:text-4xl font-extrabold leading-tight text-ink">
          Built on Proven Open-Source Infrastructure
        </h2>
        <p className="mb-8 max-w-[760px] text-base leading-relaxed text-ink-muted">
          Rather than reinventing databases, queues, or deployment scripts inside a fragile wrapper, Aerial glues
          together battle-tested self-hosted components—and exposes the same stack to the apps it builds for you.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-[1.15rem] min-[641px]:grid-cols-2 min-[1025px]:grid-cols-3">
        {TECH_STACK_LAYERS.map((layer) => (
          <Card
            key={layer.id}
            size="md"
            interactive
            role="article"
            className={cn('gap-3', layer.featured && 'col-span-full')}
            data-testid={`tech-stack-card-${layer.id}`}
          >
            <div className="flex items-center gap-[0.7rem]">
              <IconBadge tone="accent" size="md" aria-hidden="true">
                {TECH_STACK_ICONS[layer.id]}
              </IconBadge>
              <h3 className="text-base font-extrabold leading-tight text-ink">{layer.title}</h3>
            </div>
            <p className="m-0 text-sm leading-normal text-ink-muted">{layer.summary}</p>
            <ul className="m-0 flex list-none flex-wrap gap-[0.4rem] p-0" aria-label={`${layer.title} technologies`}>
              {layer.items.map((item) => (
                <li key={item}>
                  <Badge tone="accent" size="sm">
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
