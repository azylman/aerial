import type { ReactNode } from 'react';
import { Card, Icon, IconBadge } from '@aerial/ui';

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
  'github-push-proxy': <Icon name="shield" size={20} />,
  'readonly-hook-guard': <Icon name="lock" size={20} />,
  'subprocess-redaction': <Icon name="eye-off" size={20} />,
  'scoped-rbac-payments': <Icon name="key" size={20} />,
};

export function SecuritySection() {
  return (
    <div className="flex flex-col gap-7" data-testid="security-section">
      <div>
        <div className="mb-2 text-sm font-bold uppercase tracking-widest text-accent">
          Defense-in-Depth Guardrails
        </div>
        <h2 className="mb-3 text-2xl sm:text-4xl font-extrabold leading-tight text-ink">
          Security Enforced at the Boundary
        </h2>
        <p className="mb-8 max-w-[760px] text-base leading-relaxed text-ink-muted">
          Giving an autonomous agent shell, GitHub, and browser access requires deterministic controls outside the
          prompt. Every layer below runs out-of-band from the model.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-5 min-[769px]:grid-cols-2">
        {SECURITY_PILLARS.map((pillar) => (
          <Card
            key={pillar.id}
            size="md"
            padding="lg"
            interactive
            role="article"
            className="gap-[0.9rem]"
            data-testid={`security-card-${pillar.id}`}
          >
            <div className="flex items-center gap-[0.85rem]">
              <IconBadge tone="accent" size="lg" aria-hidden="true">
                {SECURITY_ICONS[pillar.id]}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-[0.15rem]">
                <span className="font-mono text-xs font-bold text-accent">{pillar.badge}</span>
                <h3 className="text-base font-extrabold leading-tight text-ink">{pillar.title}</h3>
              </div>
            </div>

            <p className="text-sm font-semibold leading-normal text-ink">{pillar.summary}</p>

            <ul className="flex list-none flex-col gap-2 text-sm leading-normal text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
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
