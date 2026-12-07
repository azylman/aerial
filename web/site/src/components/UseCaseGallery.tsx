import { useId, useState } from 'react';

export interface UseCaseStep {
  text: string;
  tag?: string;
  repo?: string;
  prLabel?: string;
  duration?: string;
}

export interface UseCaseTrigger {
  name: string;
  badge: string;
  meta?: string;
}

export interface UseCaseScenario {
  id: string;
  pill: string;
  kind: 'errand' | 'platform';
  channel: string;
  cardTitle: string;
  duration: string;
  category: string;
  trigger?: UseCaseTrigger;
  prompt: string;
  steps: readonly UseCaseStep[];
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
        duration: '4s',
      },
      {
        text: 'Open the municipal portal in a headless browser session and check review status.',
        duration: '19s',
      },
      {
        text: 'Place an outbound phone call to the permit desk when status shifts to Corrections Needed.',
        duration: '1m 12s',
      },
      {
        text: 'Save the permit reference number, call notes, and Friday resubmission deadline.',
        duration: '8s',
      },
      {
        text: 'Schedule a Thursday follow-up reminder so corrections stay ahead of the deadline.',
        duration: '5s',
      },
    ],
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
        duration: '11s',
      },
      {
        text: 'Add 2 lb of your usual espresso beans to the shopping cart.',
        duration: '9s',
      },
      {
        text: 'Post the $42.50 order total in Discord and wait for your confirmation.',
        tag: 'approved',
        duration: '38s',
      },
      {
        text: 'Issue a single-use virtual card locked to the $42.50 checkout total.',
        duration: '6s',
      },
      {
        text: 'Complete the checkout and save the order number and tracking link.',
        duration: '18s',
      },
    ],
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
        duration: '12s',
      },
      {
        text: 'Run local schema validation and open a pull request with the policy change.',
        repo: 'aerial-config',
        prLabel: 'PR #412 ↗',
        duration: '24s',
      },
      {
        text: 'Fix the missing threaded-alert fallback flagged during automated code review.',
        repo: 'aerial-config',
        tag: 'auto-fixed',
        duration: '31s',
      },
      {
        text: 'Merge the pull request once CI checks and the code review panel turn green.',
        repo: 'aerial-config',
        prLabel: 'PR #412 ↗',
        duration: '49s',
      },
      {
        text: 'Live-reload the updated wake policy across the cluster via Flux CD.',
        duration: '18s',
      },
    ],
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
        duration: '18s',
      },
      {
        text: 'Run pre-PR audits and open pull requests for each component.',
        repo: 'aerial',
        prLabel: 'PR #418 ↗',
        duration: '1m 14s',
      },
      {
        text: 'Patch a migration ordering failure caught in CI and re-verify the build.',
        repo: 'aerial',
        tag: 'auto-fixed',
        duration: '1m 32s',
      },
      {
        text: 'Build and publish the container image after code review passes.',
        repo: 'aerial',
        prLabel: 'PR #419 ↗',
        duration: '2m 20s',
      },
      {
        text: 'Wire OpenTelemetry metrics and expose the service on the LAN gateway.',
        repo: 'aerial-config',
        prLabel: 'PR #420 ↗',
        duration: '1m 18s',
      },
    ],
    stackBadges: ['Restate DAG', 'Postgres 19', 'roborev', 'Flux CD'],
    reply:
      'Your bookmark tracker is live on the LAN gateway with full-text search, Postgres 19 storage, and a dark-mode UI. All 3 pull requests merged and Grafana metrics are streaming.',
  },
  {
    id: 'proactive-cluster-triage',
    pill: 'Catch Cluster Contention',
    kind: 'platform',
    channel: '#heartbeats · Control-Plane Contention',
    cardTitle: 'Control-Plane Contention',
    duration: '1m 24s',
    category: 'Cross-Pillar · Platform + Factory',
    trigger: {
      name: 'Cluster Health Heartbeat',
      badge: 'PROACTIVE',
      meta: 'Every 30m',
    },
    prompt:
      'Scheduled cluster health check: inspect node pressure, control-plane logs, and controller status since the last watermark — stay silent unless a net-new issue needs attention.',
    steps: [
      {
        text: 'Query node metrics and pod usage over MCP — flag control-plane at 92% CPU and 63% RAM.',
        duration: '11s',
      },
      {
        text: 'Identify top consumers: parallel worker pods colliding with 10 concurrent CI runners.',
        duration: '16s',
      },
      {
        text: 'Correlate Kubernetes API timeouts with leader-election restarts on Flux and vm-operator.',
        duration: '21s',
      },
      {
        text: 'Filter out benign Postgres exporter log noise and confirm 0 firing VictoriaMetrics alerts.',
        tag: 'filtered',
        duration: '14s',
      },
      {
        text: 'Post the blast-radius summary to #heartbeats with ready-to-approve GitOps PR fixes.',
        repo: 'aerial-config',
        duration: '22s',
      },
    ],
    stackBadges: ['Durable Heartbeat', 'Victoria Stack + MCP', 'Kubernetes MCP', 'GitOps PR'],
    reply:
      'Control-plane CPU contention (92%) from parallel workers colliding with 10 CI runners caused API timeouts and leader-election restarts across Flux and vm-operator (filtered benign Postgres exporter noise). Say the word and I can check live recovery, open a PR lowering CI runner concurrency and CPU limits, or cap worker CPU limits.',
  },
  {
    id: 'refine-skill-evals',
    pill: 'Evolve a Skill with RRSI',
    kind: 'platform',
    channel: '#dev · RRSI Skill Evolution Loop',
    cardTitle: 'RRSI Skill Evolution Loop',
    duration: '8m 15s',
    category: 'Cross-Pillar · Agent + Factory + Platform',
    prompt:
      'Run a 3-round RRSI eval sweep to evolve our system design skill across all 4 engines and open a PR if a candidate wins.',
    steps: [
      {
        text: 'Spin up clean-room A/B sandboxes with fresh disposable Postgres, NATS, and Restate instances.',
        duration: '42s',
      },
      {
        text: 'Compile each generated service and run black-box chaos suites across Pulse, Forge, and Crucible.',
        duration: '2m 48s',
      },
      {
        text: 'Cluster cross-engine failures into concrete gaps and draft a focused skill update on an isolated branch.',
        repo: 'aerial',
        duration: '1m 10s',
      },
      {
        text: 'Re-benchmark the candidate across Claude Code, Codex, Google Antigravity, and Muse Code.',
        tag: 'verified',
        duration: '2m 54s',
      },
      {
        text: 'Confirm it advances the multi-engine Pareto frontier and open a pull request with trial artifacts.',
        repo: 'aerial',
        prLabel: 'PR #431 ↗',
        duration: '41s',
      },
    ],
    stackBadges: ['RRSI', 'Chaos Suites', '4 Engines', 'GitOps PR'],
    reply:
      'Completed the 3-round RRSI eval sweep across all 4 engines. The updated system design skill advanced the Pareto frontier without regressing peer engines, and the pull request is ready for your review.',
  },
];

function HeartbeatIcon() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M22 12h-4l-3 7-6-14-3 7H2" />
    </svg>
  );
}

function CircleCheckIcon({
  className,
  tone = 'ok',
}: {
  className?: string;
  tone?: 'ok' | 'warn';
}) {
  const gradId = useId();
  const topStop = tone === 'warn' ? '#E59D2C' : '#33A46B';
  const bottomStop = tone === 'warn' ? '#995A0E' : '#1A5C3A';

  return (
    <svg
      className={className}
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={topStop} />
          <stop offset="100%" stopColor={bottomStop} />
        </linearGradient>
      </defs>
      <circle cx="8" cy="8" r="7" fill={`url(#${gradId})`} />
      <circle cx="8" cy="8" r="6.5" stroke="rgba(255, 255, 255, 0.22)" strokeWidth="0.75" />
      <path
        d="M5 8.2L7 10.2L11.2 6"
        stroke="#F7FAFC"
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
          {/* (b) User prompt or proactive trigger row */}
          <div className="usecase-msg-row">
            <div
              className={`usecase-avatar ${
                activeScenario.trigger ? 'usecase-avatar-trigger' : 'usecase-avatar-user'
              }`}
              aria-hidden="true"
            >
              {activeScenario.trigger ? <HeartbeatIcon /> : 'Y'}
            </div>
            <div className="usecase-msg-content">
              <div className="usecase-msg-author">
                {activeScenario.trigger ? (
                  <>
                    <span className="usecase-author-name">{activeScenario.trigger.name}</span>
                    <span className="usecase-trigger-badge">{activeScenario.trigger.badge}</span>
                    {activeScenario.trigger.meta ? (
                      <span className="usecase-author-meta">{activeScenario.trigger.meta}</span>
                    ) : null}
                  </>
                ) : (
                  <>
                    <span className="usecase-author-name">You</span>
                    <span className="usecase-author-meta">Discord</span>
                  </>
                )}
              </div>
              <div
                className={`usecase-prompt-bubble ${
                  activeScenario.trigger ? 'usecase-trigger-bubble' : ''
                }`.trim()}
                data-testid="usecase-prompt"
              >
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
                <div className="usecase-embed-header">
                  <div className="usecase-embed-title-row">
                    <CircleCheckIcon className="usecase-embed-header-icon" />
                    <span className="usecase-embed-title">{activeScenario.cardTitle}</span>
                  </div>
                  <div className="usecase-embed-status">
                    Done · {activeScenario.steps.length} of {activeScenario.steps.length} completed
                  </div>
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
                          tone={step.tag ? 'warn' : 'ok'}
                        />
                        <span className="usecase-step-text">
                          {step.text}
                          {step.repo ? (
                            <span className="usecase-step-repo">{step.repo}</span>
                          ) : null}
                          {step.tag ? (
                            <span className="usecase-step-tag">{step.tag}</span>
                          ) : null}
                          {step.duration ? (
                            <span className="usecase-step-duration"> · {step.duration}</span>
                          ) : null}
                        </span>
                        {step.prLabel ? (
                          <span className="usecase-step-pr">{step.prLabel}</span>
                        ) : null}
                      </div>
                    </li>
                  ))}
                </ul>

                <div className="usecase-embed-footer">
                  <span className="usecase-embed-count">Duration {activeScenario.duration}</span>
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
