import type { ReactNode } from 'react';
import { Card } from '@aerial/ui';

export interface SecurityPillar {
  id: string;
  title: string;
  badge: string;
  summary: string;
  bullets: readonly string[];
}

export const SECURITY_PILLARS: readonly SecurityPillar[] = [
  {
    id: 'github-push-proxy',
    title: 'GitHub & Git Push Proxy',
    badge: 'Egress Proxy Service',
    summary: 'Agents never hold a GitHub token in their environment or git config.',
    bullets: [
      'A standalone egress-proxy Service, reachable only from labelled client pods, injects GitHub credentials in memory on outbound API and smart-HTTP requests.',
      'Fail-closed packfile scanning unpacks blobs and deltas on every git push and inspects API writes for secrets before egress.',
      'Container registry token requests are restricted to pull-only repository scopes.',
    ],
  },
  {
    id: 'readonly-hook-guard',
    title: 'Read-Only Mounts & Pre-Tool Hook',
    badge: ':ro Mounts + Go hook-guard',
    summary: 'Live cluster codebases cannot be edited in place, even if a prompt goes sideways.',
    bullets: [
      'Base repositories stay mounted strictly read-only; workers author and test changes in disposable clones.',
      'A compiled Go pre-tool hook intercepts every tool call before execution to block hazardous commands and credential reads.',
      'The same hook enforces durable scheduling by blocking ephemeral local background timers.',
    ],
  },
  {
    id: 'subprocess-redaction',
    title: 'Zero-Secret Subprocesses & Redaction',
    badge: 'Env Scrubbing + OTel / Logs',
    summary: 'Credentials stay out of child shells, trace spans, logs, and chat replies.',
    bullets: [
      'Agent CLI subprocesses spawn with API keys, database passwords, and tokens stripped from their environment.',
      'OpenTelemetry trace collectors and log pipelines redact registered secrets and encoded variants automatically.',
      'Aerial never writes plaintext tokens to disk, shell history, or git configuration files.',
    ],
  },
  {
    id: 'scoped-rbac-payments',
    title: 'Scoped Secrets, RBAC & Payments',
    badge: 'Infisical + K8s RBAC + Stripe',
    summary: 'Privileges are scoped per service, per agent identity, and per user.',
    bullets: [
      'Infisical and External Secrets Operator sync per-service Kubernetes Secrets with distinct RBAC boundaries per agent.',
      'Multi-user chat turns carry verified admin flags so non-admin users cannot trigger system mutations.',
      'Web errands use scoped 1Password logins and approval-gated single-use Stripe virtual cards.',
    ],
  },
];

const SECURITY_ICONS: Readonly<Record<string, ReactNode>> = {
  'github-push-proxy': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
      <path d="M9 12l2 2 4-4" />
    </svg>
  ),
  'readonly-hook-guard': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="3" y="11" width="18" height="11" rx="2" ry="2" />
      <path d="M7 11V7a5 5 0 0 1 10 0v4" />
    </svg>
  ),
  'subprocess-redaction': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" />
      <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" />
      <line x1="1" y1="1" x2="23" y2="23" />
    </svg>
  ),
  'scoped-rbac-payments': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M21 2l-2 2m-7.61 7.61a5.5 5.5 0 1 1-7.778 7.778 5.5 5.5 0 0 1 7.777-7.777zm0 0L15.5 7.5m0 0l3 3L22 7l-3-3m-3.5 3.5L19 4" />
    </svg>
  ),
};

export function SecuritySection() {
  return (
    <div className="flex flex-col gap-7" data-testid="security-section">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Defense-in-Depth Guardrails
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Security Enforced at the Boundary
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Giving an autonomous agent shell, GitHub, and browser access requires deterministic controls outside the
          prompt. Every layer below runs out-of-band from the model.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-5 min-[769px]:grid-cols-2">
        {SECURITY_PILLARS.map((pillar) => (
          <Card
            key={pillar.id}
            variant="glass"
            size="md"
            role="article"
            className="gap-[0.9rem] rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-6 backdrop-blur-md transition-[border-color,background-color] duration-150 ease-out hover:border-accent/55"
            data-testid={`security-card-${pillar.id}`}
          >
            <div className="flex items-center gap-[0.85rem]">
              <span
                className="inline-flex size-10 shrink-0 items-center justify-center rounded-[0.55rem] border border-accent/35 bg-accent/12 text-accent"
                aria-hidden="true"
              >
                {SECURITY_ICONS[pillar.id]}
              </span>
              <div className="flex min-w-0 flex-col gap-[0.15rem]">
                <span className="font-mono text-[0.72rem] font-bold text-accent">{pillar.badge}</span>
                <h3 className="text-[1.0625rem] font-extrabold leading-[1.25] text-ink">{pillar.title}</h3>
              </div>
            </div>

            <p className="text-sm font-semibold leading-[1.45] text-ink">{pillar.summary}</p>

            <ul className="flex list-none flex-col gap-2 text-sm leading-[1.45] text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
              {pillar.bullets.map((bullet) => (
                <li key={bullet}>{bullet}</li>
              ))}
            </ul>
          </Card>
        ))}
      </div>
    </div>
  );
}
