import type { ReactNode } from 'react';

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
    <div className="tech-stack-container" data-testid="tech-stack-section">
      <div className="tech-stack-header">
        <div className="section-eyebrow">Under the Hood · Tech Stack</div>
        <h2 className="section-title">Built on Proven Open-Source Infrastructure</h2>
        <p className="section-subtitle">
          Rather than reinventing databases, queues, or deployment scripts inside a fragile wrapper, Aerial glues
          together battle-tested self-hosted components—and exposes the same stack to the apps it builds for you.
        </p>
      </div>

      <div className="tech-stack-grid">
        {TECH_STACK_LAYERS.map((layer) => (
          <article
            key={layer.id}
            className={layer.featured ? 'tech-stack-card tech-stack-card--featured' : 'tech-stack-card'}
            data-testid={`tech-stack-card-${layer.id}`}
          >
            <div className="tech-stack-card-header">
              <span className="tech-stack-icon-box" aria-hidden="true">
                {TECH_STACK_ICONS[layer.id]}
              </span>
              <h3 className="tech-stack-card-title">{layer.title}</h3>
            </div>
            <p className="tech-stack-card-summary">{layer.summary}</p>
            <ul className="tech-stack-chips" aria-label={`${layer.title} technologies`}>
              {layer.items.map((item) => (
                <li key={item} className="tech-stack-chip">
                  {item}
                </li>
              ))}
            </ul>
          </article>
        ))}
      </div>
    </div>
  );
}
