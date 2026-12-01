import type { ReactNode } from 'react';

export interface SecurityPillar {
  id: string;
  title: string;
  badge: string;
  summary: string;
  bullets: readonly string[];
  handbookHref: string;
}

export const SECURITY_PILLARS: readonly SecurityPillar[] = [
  {
    id: 'github-push-proxy',
    title: 'GitHub & Git Push Proxy',
    badge: 'Loopback Egress Proxy',
    summary: 'Agents never hold a GitHub token in their environment or git config.',
    bullets: [
      'A pod-local loopback proxy injects GitHub credentials in memory on outbound API and smart-HTTP requests.',
      'Fail-closed packfile scanning unpacks blobs and deltas on every git push and inspects API writes for secrets before egress.',
      'Container registry token requests are restricted to pull-only repository scopes.',
    ],
    handbookHref: '#/docs/security-guardrails#section-github-push-proxy',
  },
  {
    id: 'readonly-hook-guard',
    title: 'Read-Only Mounts & Pre-Tool Hook',
    badge: ':ro Mounts + Go hook-guard',
    summary: 'Live cluster codebases cannot be edited in place, even if a prompt goes sideways.',
    bullets: [
      'Base repositories stay mounted strictly read-only; workers author and test changes in disposable clones.',
      'A compiled Go pre-tool hook intercepts every tool call before execution to block hazardous commands and credential reads.',
      'Enforces durable scheduling by blocking ephemeral local background timers.',
    ],
    handbookHref: '#/docs/security-guardrails#section-hook-guard',
  },
  {
    id: 'subprocess-redaction',
    title: 'Zero-Secret Subprocesses & Redaction',
    badge: 'Env Scrubbing + OTel / Logs',
    summary: 'Credentials stay out of child shells, trace spans, logs, and chat replies.',
    bullets: [
      'Agent CLI subprocesses spawn with API keys, database passwords, and tokens stripped from their environment.',
      'OpenTelemetry trace collectors and log pipelines redact registered secrets and encoded variants automatically.',
      'No plaintext tokens are written to disk, shell history, or git configuration files.',
    ],
    handbookHref: '#/docs/security-guardrails#section-credential-sanitization',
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
    handbookHref: '#/docs/security-guardrails#section-rbac-privilege',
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
    <div className="security-section-container" data-testid="security-section">
      <div className="security-section-header">
        <div className="section-eyebrow">Defense-in-Depth Guardrails</div>
        <h2 className="section-title">Security Enforced at the Boundary</h2>
        <p className="section-subtitle">
          Giving an autonomous agent shell, GitHub, and browser access requires deterministic controls outside the
          prompt. Every layer below runs out-of-band from the model.
        </p>
      </div>

      <div className="security-pillars-grid">
        {SECURITY_PILLARS.map((pillar) => (
          <article key={pillar.id} className="security-pillar-card" data-testid={`security-card-${pillar.id}`}>
            <div className="security-card-top">
              <span className="security-icon-box" aria-hidden="true">
                {SECURITY_ICONS[pillar.id]}
              </span>
              <div className="security-card-headings">
                <span className="security-card-badge">{pillar.badge}</span>
                <h3 className="security-card-title">{pillar.title}</h3>
              </div>
            </div>

            <p className="security-card-summary">{pillar.summary}</p>

            <ul className="stage-item-list">
              {pillar.bullets.map((bullet) => (
                <li key={bullet}>{bullet}</li>
              ))}
            </ul>

            <a href={pillar.handbookHref} className="security-card-link">
              Read specification →
            </a>
          </article>
        ))}
      </div>

      <div className="security-footer-cta">
        <a href="#/docs/security-guardrails" className="btn-secondary" data-testid="security-handbook-cta">
          Explore Ch. 6: Security &amp; Defense-in-Depth →
        </a>
      </div>
    </div>
  );
}
