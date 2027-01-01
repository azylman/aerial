import type { ReactNode } from 'react';
import { Card, Heading, Icon, IconBadge, Text } from '@aerial/ui';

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
        <Text as="div" size="sm" tone="accent" weight="bold" uppercase className="mb-2">
          Defense-in-Depth Guardrails
        </Text>
        <Heading level={2} size="3xl" className="mb-3">
          Security Enforced at the Boundary
        </Heading>
        <Text size="base" tone="muted" className="mb-8 max-w-3xl">
          Giving an autonomous agent shell, GitHub, and browser access requires deterministic controls outside the
          prompt. Every layer below runs out-of-band from the model.
        </Text>
      </div>

      <div className="grid grid-cols-1 gap-5 md:grid-cols-2">
        {SECURITY_PILLARS.map((pillar) => (
          <Card
            key={pillar.id}
            interactive
            role="article"
            className="gap-3.5"
            data-testid={`security-card-${pillar.id}`}
          >
            <div className="flex items-center gap-3.5">
              <IconBadge tone="accent" size="md" aria-hidden="true">
                {SECURITY_ICONS[pillar.id]}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" size="xs" tone="accent" weight="bold" mono>{pillar.badge}</Text>
                <Heading level={3} size="md">{pillar.title}</Heading>
              </div>
            </div>

            <Text size="sm" weight="semibold">{pillar.summary}</Text>

            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {pillar.bullets.map((bullet) => (
                <li key={bullet} className="flex items-start gap-2">
                  <Text as="span" size="sm" tone="accent" weight="bold" aria-hidden="true">•</Text>
                  <Text as="span" size="sm" className="min-w-0 flex-1">{bullet}</Text>
                </li>
              ))}
            </ul>
          </Card>
        ))}
      </div>
    </div>
  );
}
