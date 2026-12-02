import { useState } from 'react';

export interface UseCaseStep {
  text: string;
  tag?: string;
  repo?: string;
  prLabel?: string;
  detail?: string;
}

export interface UseCaseScenario {
  id: string;
  pill: string;
  kind: 'errand' | 'platform';
  channel: string;
  cardTitle: string;
  duration: string;
  category: string;
  prompt: string;
  steps: readonly UseCaseStep[];
  quote: string;
  stackBadges: readonly string[];
  reply: string;
}

export const USE_CASE_SCENARIOS: readonly UseCaseScenario[] = [
  {
    id: 'portal-watch-phone',
    pill: 'Track a City Permit',
    kind: 'errand',
    channel: '#errands · City Permit Follow-Up',
    cardTitle: 'City Permit Follow-Up',
    duration: '1m 48s',
    category: 'Everyday AI Agent',
    prompt:
      'Check the city permit portal every morning, call the office if our review status changes, and summarize the update in Discord.',
    steps: [
      {
        text: 'Register a silent daily morning check for the permit portal in Postgres.',
        detail: 'scheduled · 4s',
      },
      {
        text: 'Open the municipal portal in a headless browser session and check review status.',
        detail: 'portal checked · 19s',
      },
      {
        text: 'Place an outbound phone call to the permit desk when status shifts to Corrections Needed.',
        detail: 'call completed · 1m 12s',
      },
      {
        text: 'Save the permit reference number, call notes, and Friday resubmission deadline.',
        detail: 'notes saved · 8s',
      },
      {
        text: 'Schedule a Thursday follow-up reminder so corrections stay ahead of the deadline.',
        detail: 'reminder armed · 5s',
      },
    ],
    quote: 'Call wrapped — permit desk confirmed they only need the updated site plan sheet.',
    stackBadges: ['Kernel', 'Twilio', 'Durable Watch', 'pgvector + Dreaming'],
    reply:
      "Called the permit desk after your status changed to Corrections Needed — they only need the updated site plan sheet. Saved the permit reference and call notes, and scheduled a Thursday reminder ahead of Friday's deadline.",
  },
  {
    id: 'web-checkout',
    pill: 'Reorder Espresso Beans',
    kind: 'errand',
    channel: '#errands · Espresso Bean Reorder',
    cardTitle: 'Espresso Bean Reorder',
    duration: '1m 22s',
    category: 'Everyday AI Agent',
    prompt:
      'Reorder our usual espresso beans and confirm the total with me before paying.',
    steps: [
      {
        text: 'Sign in to the roaster account using credentials from the encrypted vault.',
        detail: 'session authenticated · 11s',
      },
      {
        text: 'Add 2 lb of your usual espresso beans to the shopping cart.',
        detail: 'cart updated · 9s',
      },
      {
        text: 'Post the $42.50 order total in Discord and wait for your confirmation.',
        tag: 'approved',
        detail: 'user approved · 38s',
      },
      {
        text: 'Issue a single-use virtual card locked to the $42.50 checkout total.',
        detail: 'single-use card issued · 6s',
      },
      {
        text: 'Complete the checkout and save the order number and tracking link.',
        detail: 'order #4819 placed · 18s',
      },
    ],
    quote: 'Approval received — completing checkout with the single-use card.',
    stackBadges: ['Kernel', '1Password', 'Stripe Virtual Card'],
    reply:
      'Order #4819 is placed for $42.50 using a single-use virtual card, and the tracking link is saved for delivery updates.',
  },
  {
    id: 'self-modify-agent',
    pill: 'Quiet a Noisy Channel',
    kind: 'platform',
    channel: '#dev · Quiet #ops Channel',
    cardTitle: 'Quiet #ops Channel',
    duration: '2m 14s',
    category: 'Cross-Pillar · Agent + Factory',
    prompt:
      'Stop waking up in #ops unless someone mentions you or a production alert fires.',
    steps: [
      {
        text: 'Update the #ops channel wake rule in the configuration repository.',
        repo: 'aerial-config',
        detail: 'wake policy updated · 12s',
      },
      {
        text: 'Run local schema validation and open a pull request with the policy change.',
        repo: 'aerial-config',
        prLabel: 'PR #412 ↗',
        detail: 'schema valid · PR opened · 24s',
      },
      {
        text: 'Fix the missing threaded-alert fallback flagged during automated code review.',
        repo: 'aerial-config',
        tag: 'auto-fixed',
        detail: 'review finding patched · 31s',
      },
      {
        text: 'Merge the pull request once CI checks and the code review panel turn green.',
        repo: 'aerial-config',
        prLabel: 'PR #412 ↗',
        detail: 'checks green · merged · 49s',
      },
      {
        text: 'Live-reload the updated wake policy across the cluster via Flux CD.',
        detail: 'Flux CD synced · 18s',
      },
    ],
    quote: 'Review finding patched and CI is green — Flux CD synced the new policy.',
    stackBadges: ['GitOps PR', 'roborev', 'GitHub Actions', 'Flux CD'],
    reply:
      'Updated #ops to stay silent unless mentioned or triggered by a production alert. Patched the threaded-alert fallback caught in review and rolled out the policy with a zero-restart Flux CD reload.',
  },
  {
    id: 'ship-homelab-app',
    pill: 'Ship a Homelab App',
    kind: 'platform',
    channel: '#dev · Zero-to-Live Homelab App',
    cardTitle: 'Zero-to-Live Homelab App',
    duration: '6m 42s',
    category: 'Cross-Pillar · Agent + Factory + Platform',
    prompt:
      'Build a self-hosted bookmark tracker with full-text search, Postgres storage, and a dark-mode UI.',
    steps: [
      {
        text: 'Split the backend API, Postgres 19 schema, and dark-mode UI across parallel workers.',
        detail: '3 parallel workers · 18s',
      },
      {
        text: 'Run pre-PR audits and open pull requests for each component.',
        repo: 'aerial',
        prLabel: 'PR #418 ↗',
        detail: 'pre-PR audits passed · 1m 14s',
      },
      {
        text: 'Patch a migration ordering failure caught in CI and re-verify the build.',
        repo: 'aerial',
        tag: 'auto-fixed',
        detail: 'migration order fixed · 1m 32s',
      },
      {
        text: 'Build and publish the container image after code review passes.',
        repo: 'aerial',
        prLabel: 'PR #419 ↗',
        detail: 'merged & image built · 2m 20s',
      },
      {
        text: 'Wire OpenTelemetry metrics and expose the service on the LAN gateway.',
        repo: 'aerial-config',
        prLabel: 'PR #420 ↗',
        detail: 'merged & synced · 1m 18s',
      },
    ],
    quote: 'All 3 pull requests merged — Flux CD reconciled the new service.',
    stackBadges: ['Restate DAG', 'Postgres 19', 'roborev', 'Flux CD'],
    reply:
      'Your bookmark tracker is live on the LAN gateway with full-text search, Postgres 19 storage, and a dark-mode UI. All 3 pull requests merged and Grafana metrics are streaming.',
  },
  {
    id: 'triage-auto-fix',
    pill: 'Fix a Latency Spike',
    kind: 'platform',
    channel: '#dev · Voice Latency Spike',
    cardTitle: 'Voice Latency Spike',
    duration: '3m 08s',
    category: 'Cross-Pillar · Platform + Factory',
    prompt:
      'Why did voice response latency spike during the midnight database backup?',
    steps: [
      {
        text: 'Query metrics, logs, and traces over MCP around the midnight backup window.',
        detail: 'telemetry queried · 14s',
      },
      {
        text: 'Correlate backup table locks with connection pool saturation in active requests.',
        detail: 'root cause isolated · 22s',
      },
      {
        text: 'Write a regression test reproducing the connection pool timeout.',
        repo: 'aerial',
        detail: 'regression test added · 36s',
      },
      {
        text: 'Isolate backup connections in a pull request and pass automated code review.',
        repo: 'aerial',
        tag: 'verified',
        prLabel: 'PR #425 ↗',
        detail: 'review green · merged · 1m 12s',
      },
      {
        text: 'Roll out the patched service via Flux CD and verify latency recovers.',
        detail: 'Flux CD rolled out · p95 < 400ms · 44s',
      },
    ],
    quote: 'Patched build deployed — voice p95 latency dropped back under 400ms.',
    stackBadges: ['Victoria Stack + MCP', 'OpenTelemetry', 'roborev', 'Flux CD'],
    reply:
      'Midnight backup table locks were saturating the shared connection pool and stalling voice turns. Isolated backup queries onto a dedicated pool, verified the fix with a regression test, and voice p95 latency is back under 400ms.',
  },
  {
    id: 'refine-skill-evals',
    pill: 'Refine a Skill with Chaos Evals',
    kind: 'platform',
    channel: '#dev · Skill Eval Refinement Loop',
    cardTitle: 'Skill Eval Refinement Loop',
    duration: '8m 15s',
    category: 'Cross-Pillar · Agent + Factory + Platform',
    prompt:
      'Run a 3-round eval sweep to tighten our system design skill across all 4 engines and open a PR if a candidate wins.',
    steps: [
      {
        text: 'Spin up clean-room A/B sandboxes with fresh disposable Postgres, NATS, and Restate instances.',
        detail: 'sandboxes provisioned · 42s',
      },
      {
        text: 'Compile each generated service and run black-box chaos suites across Pulse, Forge, and Crucible.',
        detail: '3 chaos suites passed · 2m 48s',
      },
      {
        text: 'Cluster cross-engine failures into concrete gaps and draft a focused skill update on an isolated branch.',
        repo: 'aerial',
        detail: 'skill branch drafted · 1m 10s',
      },
      {
        text: 'Re-benchmark the candidate across Claude Code, Codex, Google Antigravity, and Muse Code.',
        tag: 'verified',
        detail: '4 engines benchmarked · 2m 54s',
      },
      {
        text: 'Confirm it advances the multi-engine Pareto frontier and open a pull request with trial artifacts.',
        repo: 'aerial',
        prLabel: 'PR #431 ↗',
        detail: 'Pareto frontier advanced · 41s',
      },
    ],
    quote: '3-round sweep complete — candidate advanced the multi-engine Pareto frontier with zero regressions.',
    stackBadges: ['Clean-Room A/B', 'Chaos Suites', '4 Engines', 'GitOps PR'],
    reply:
      'Completed the 3-round chaos eval sweep across all 4 engines. The updated system design skill advanced the Pareto frontier without regressing peer engines, and the pull request is ready for your review.',
  },
];

function CircleCheckIcon({ className }: { className?: string }) {
  return (
    <svg
      className={className}
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
    >
      <circle cx="8" cy="8" r="7" fill="currentColor" />
      <path
        d="M5 8.2L7 10.2L11.2 6"
        stroke="var(--ae-canvas)"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

const DEFAULT_SCENARIO: UseCaseScenario = USE_CASE_SCENARIOS[0]!;

export function UseCaseGallery() {
  const [activeScenarioId, setActiveScenarioId] = useState<string>(DEFAULT_SCENARIO.id);

  const activeScenario =
    USE_CASE_SCENARIOS.find((s) => s.id === activeScenarioId) ?? DEFAULT_SCENARIO;

  return (
    <div className="usecase-gallery" data-testid="use-case-gallery">
      <div className="usecase-header">
        <div className="section-eyebrow">Day-in-the-Life Workflows</div>
        <h2 className="section-title">What Aerial Does in Practice</h2>
        <p className="section-subtitle">
          Explore how Aerial handles everyday browser, phone, and scheduling errands alongside
          autonomous code delivery, cross-repository releases, and incident triage.
        </p>

        {/* Compact 6-pill scenario selector */}
        <div className="usecase-tabs" role="tablist" aria-label="Use cases navigation">
          {USE_CASE_SCENARIOS.map((scenario) => {
            const isSelected = activeScenario.id === scenario.id;
            return (
              <button
                key={scenario.id}
                type="button"
                role="tab"
                aria-selected={isSelected}
                aria-controls="usecase-active-panel"
                className={`usecase-pill-btn ${isSelected ? 'active' : ''}`}
                onClick={() => setActiveScenarioId(scenario.id)}
                data-testid={`usecase-tab-${scenario.id}`}
              >
                <span
                  className={`usecase-pill-dot ${
                    scenario.kind === 'errand' ? 'dot-errand' : 'dot-platform'
                  }`}
                  aria-hidden="true"
                />
                <span className="usecase-pill-label">{scenario.pill}</span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Chat-native Discord thread card */}
      <div
        className="usecase-thread-card"
        id="usecase-active-panel"
        role="tabpanel"
        data-testid="usecase-active-panel"
      >
        {/* (a) Thread header */}
        <div className="usecase-thread-header">
          <span className="usecase-thread-channel">{activeScenario.channel}</span>
          <span
            className={`usecase-category-pill ${
              activeScenario.kind === 'errand' ? 'cat-errand' : 'cat-platform'
            }`}
          >
            {activeScenario.category}
          </span>
        </div>

        <div className="usecase-thread-body">
          {/* (b) User prompt row */}
          <div className="usecase-msg-row">
            <div className="usecase-avatar usecase-avatar-user" aria-hidden="true">
              Y
            </div>
            <div className="usecase-msg-content">
              <div className="usecase-msg-author">
                <span className="usecase-author-name">You</span>
                <span className="usecase-author-meta">Discord</span>
              </div>
              <div className="usecase-prompt-bubble" data-testid="usecase-prompt">
                {activeScenario.prompt}
              </div>
            </div>
          </div>

          {/* (c) Aerial progress-checklist embed row */}
          <div className="usecase-msg-row">
            <div className="usecase-avatar usecase-avatar-agent" aria-hidden="true">
              A
            </div>
            <div className="usecase-msg-content">
              <div className="usecase-msg-author">
                <span className="usecase-author-name">Aerial</span>
                <span className="usecase-agent-badge">AGENT</span>
              </div>
              <div className="usecase-embed-card">
                <div className="usecase-embed-title-row">
                  <CircleCheckIcon className="usecase-embed-header-icon" />
                  <span className="usecase-embed-title">{activeScenario.cardTitle}</span>
                </div>

                <ul className="usecase-checklist">
                  {activeScenario.steps.map((step, idx) => (
                    <li
                      key={idx}
                      className="usecase-checklist-item"
                      data-testid={`usecase-step-${idx}`}
                    >
                      <div className="usecase-step-line1">
                        <CircleCheckIcon
                          className={`usecase-step-check ${
                            step.tag ? 'check-warn' : 'check-ok'
                          }`}
                        />
                        <span className="usecase-step-text">
                          {step.text}
                          {step.repo ? (
                            <span className="usecase-step-repo">{step.repo}</span>
                          ) : null}
                          {step.tag ? (
                            <span className="usecase-step-tag">{step.tag}</span>
                          ) : null}
                        </span>
                        {step.prLabel ? (
                          <span className="usecase-step-pr">{step.prLabel}</span>
                        ) : null}
                      </div>
                      {step.detail ? (
                        <div className="usecase-step-subline">{step.detail}</div>
                      ) : null}
                    </li>
                  ))}
                </ul>

                <blockquote className="usecase-embed-quote">
                  {activeScenario.quote}
                </blockquote>

                <div className="usecase-embed-footer">
                  <span className="usecase-embed-count">
                    {activeScenario.steps.length} of {activeScenario.steps.length} done · Duration{' '}
                    {activeScenario.duration}
                  </span>
                  <div className="usecase-embed-badges">
                    {activeScenario.stackBadges.map((badge, idx) => (
                      <span key={idx} className="usecase-stack-badge">
                        {badge}
                      </span>
                    ))}
                  </div>
                </div>
              </div>
            </div>
          </div>

          {/* (d) Aerial separate final reply row */}
          <div className="usecase-msg-row">
            <div className="usecase-avatar usecase-avatar-agent" aria-hidden="true">
              A
            </div>
            <div className="usecase-msg-content">
              <div className="usecase-msg-author">
                <span className="usecase-author-name">Aerial</span>
                <span className="usecase-agent-badge">AGENT</span>
              </div>
              <div className="usecase-reply-bubble" data-testid="usecase-outcome">
                {activeScenario.reply}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
