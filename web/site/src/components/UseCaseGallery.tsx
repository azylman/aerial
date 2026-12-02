import { useState } from 'react';

export interface UseCaseStep {
  text: string;
  tag?: string;
}

export interface UseCaseScenario {
  id: string;
  pill: string;
  kind: 'errand' | 'platform';
  channel: string;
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
    category: 'Everyday AI Agent',
    prompt:
      'Check the city permit portal every morning, call the office if our review status changes, and summarize the update in Discord.',
    steps: [
      { text: 'Register a silent daily morning check for the permit portal in Postgres.' },
      { text: 'Open the municipal portal in a headless browser session and check review status.' },
      { text: 'Place an outbound phone call to the permit desk when status shifts to Corrections Needed.' },
      { text: 'Save the permit reference number, call notes, and Friday resubmission deadline.' },
      { text: 'Schedule a Thursday follow-up reminder so corrections stay ahead of the deadline.' },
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
    category: 'Everyday AI Agent',
    prompt:
      'Reorder our usual espresso beans and confirm the total with me before paying.',
    steps: [
      { text: 'Sign in to the roaster account using credentials from the encrypted vault.' },
      { text: 'Add 2 lb of your usual espresso beans to the shopping cart.' },
      { text: 'Post the $42.50 order total in Discord and wait for your confirmation.', tag: 'approved' },
      { text: 'Issue a single-use virtual card locked to the $42.50 checkout total.' },
      { text: 'Complete the checkout and save the order number and tracking link.' },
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
    category: 'Cross-Pillar · Agent + Factory',
    prompt:
      'Stop waking up in #ops unless someone mentions you or a production alert fires.',
    steps: [
      { text: 'Update the #ops channel wake rule in the configuration repository.' },
      { text: 'Run local schema validation and open a pull request with the policy change.' },
      { text: 'Fix the missing threaded-alert fallback flagged during automated code review.', tag: 'auto-fixed' },
      { text: 'Merge the pull request once CI checks and the code review panel turn green.' },
      { text: 'Live-reload the updated wake policy across the cluster via Flux CD.' },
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
    category: 'Cross-Pillar · Agent + Factory + Platform',
    prompt:
      'Build a self-hosted bookmark tracker with full-text search, Postgres storage, and a dark-mode UI.',
    steps: [
      { text: 'Split the backend API, Postgres 19 schema, and dark-mode UI across parallel workers.' },
      { text: 'Run pre-PR audits and open pull requests for each component.' },
      { text: 'Patch a migration ordering failure caught in CI and re-verify the build.', tag: 'auto-fixed' },
      { text: 'Build and publish the container image after code review passes.' },
      { text: 'Wire OpenTelemetry metrics and expose the service on the LAN gateway.' },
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
    category: 'Cross-Pillar · Platform + Factory',
    prompt:
      'Why did voice response latency spike during the midnight database backup?',
    steps: [
      { text: 'Query metrics, logs, and traces over MCP around the midnight backup window.' },
      { text: 'Correlate backup table locks with connection pool saturation in active requests.' },
      { text: 'Write a regression test reproducing the connection pool timeout.' },
      { text: 'Isolate backup connections in a pull request and pass automated code review.', tag: 'verified' },
      { text: 'Roll out the patched service via Flux CD and verify latency recovers.' },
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
    category: 'Cross-Pillar · Agent + Factory + Platform',
    prompt:
      'Run a 3-round chaos eval sweep to tighten our system-design-resilience SKILL.md across all 4 engines and open a PR if a candidate advances the Pareto frontier.',
    steps: [
      { text: 'Launch sterile bubblewrap control and treatment sandboxes with ephemeral Postgres, NATS, and Restate sidecars.' },
      { text: 'Compile each workspace and run deterministic black-box chaos graders across Pulse, Forge, and Crucible.' },
      { text: 'Analyze cross-engine failure modes and draft a targeted SKILL.md revision on an isolated eval/* branch.' },
      { text: 'Re-run the candidate across Claude Code, Codex, Google Antigravity, and Muse Code to confirm zero regressions.', tag: 'verified' },
      { text: 'Record the updated multi-engine Pareto frontier and open a pull request for the winning skill revision.' },
    ],
    quote: '3-round sweep complete — candidate advanced the multi-engine Pareto frontier with zero regressions.',
    stackBadges: ['bubblewrap', 'Chaos Graders', 'Restate DAG', '4 Engines'],
    reply:
      'Completed the 3-round chaos eval sweep across all 4 engines. The revised system-design-resilience SKILL.md advanced the Pareto frontier without regressing peer engines, and the skill PR is ready for your review.',
  },
];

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
                  <span className="usecase-embed-dot" aria-hidden="true" />
                  <span className="usecase-embed-title">Done</span>
                </div>

                <ul className="usecase-checklist">
                  {activeScenario.steps.map((step, idx) => (
                    <li
                      key={idx}
                      className="usecase-checklist-item"
                      data-testid={`usecase-step-${idx}`}
                    >
                      <span
                        className={`usecase-step-check ${
                          step.tag ? 'check-warn' : 'check-ok'
                        }`}
                        aria-hidden="true"
                      >
                        ✓
                      </span>
                      <span className="usecase-step-text">
                        {step.text}
                        {step.tag ? (
                          <span className="usecase-step-tag">{step.tag}</span>
                        ) : null}
                      </span>
                    </li>
                  ))}
                </ul>

                <blockquote className="usecase-embed-quote">
                  {activeScenario.quote}
                </blockquote>

                <div className="usecase-embed-footer">
                  <span className="usecase-embed-count">
                    {activeScenario.steps.length} of {activeScenario.steps.length} done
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
