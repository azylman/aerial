import { useId, useState } from 'react';
import { Badge, Card, Tabs, cn } from '@aerial/ui';

export interface UseCaseStep {
  text: string;
  tag?: string;
  repo?: string;
  prLabel?: string;
  duration?: string;
}

export interface ProactiveOption {
  id: string;
  label: string;
  selected?: boolean;
}

export interface ProactiveAlert {
  badge: string;
  meta: string;
  options: readonly ProactiveOption[];
  userChoice: string;
}

export interface UseCaseScenario {
  id: string;
  pill: string;
  kind: 'errand' | 'platform';
  channel: string;
  cardTitle: string;
  duration: string;
  category: string;
  proactive?: ProactiveAlert;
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
    id: 'proactive-email-restock',
    pill: 'Catch Backorder Restock',
    kind: 'errand',
    channel: '#errands · Backordered Item Restocked',
    cardTitle: 'Backorder Restock Checkout',
    duration: '1m 04s',
    category: 'Everyday AI Agent',
    proactive: {
      badge: 'PROACTIVE',
      meta: 'Detected via Gmail Watch',
      options: [
        { id: 'buy-now', label: 'Order Now with Virtual Card ($149) (Rec)', selected: true },
        { id: 'add-to-cart', label: 'Add to Cart & Hold for Review' },
        { id: 'snooze-watch', label: 'Skip This Batch & Keep Watching' },
      ],
      userChoice: 'Order Now with Virtual Card ($149) — grab it before it sells out again.',
    },
    prompt:
      'A restock email just landed in Gmail: the ergonomic monitor arm you have been watching came off backorder — 4 units are live at $149.00 with free shipping. Verified the product page is actually in stock. How do you want to handle it?',
    steps: [
      {
        text: 'Open the product link from the Gmail restock alert in a headless browser session and verify stock.',
        duration: '8s',
      },
      {
        text: 'Sign in to the merchant account with scoped vault credentials and add 1 unit to the cart.',
        duration: '12s',
      },
      {
        text: 'Confirm the $149.00 checkout total matches your approved limit with zero extra fees.',
        tag: 'verified',
        duration: '6s',
      },
      {
        text: 'Issue a single-use Stripe virtual card locked to $149.00 and submit the order.',
        duration: '24s',
      },
      {
        text: 'Archive the restock alert, disable the Gmail watch, and save the order confirmation to memory.',
        duration: '14s',
      },
    ],
    stackBadges: ['Gmail MCP', 'Kernel', '1Password', 'Stripe Virtual Card'],
    reply:
      'Ordered the ergonomic monitor arm for $149.00 on a single-use virtual card (Order #7312, arriving Thursday). Archived the restock email, turned off the inbox watch, and saved the receipt.',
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
      'Your bookmark tracker is live on the LAN gateway with full-text search, Postgres 19 storage, and a dark-mode UI. All 3 pull requests merged and metrics are streaming to VictoriaMetrics and Perses.',
  },
  {
    id: 'proactive-cluster-triage',
    pill: 'Catch Disk I/O Stall',
    kind: 'platform',
    channel: '#ops · Storage Node Disk I/O Stall',
    cardTitle: 'Disk I/O Remediation',
    duration: '2m 08s',
    category: 'Cross-Pillar · Platform + Factory',
    proactive: {
      badge: 'PROACTIVE',
      meta: 'Detected via Telemetry',
      options: [
        { id: 'throttle-stagger', label: 'Throttle Cache & Stagger Compaction (Rec)', selected: true },
        { id: 'move-volume', label: 'Move Cache to Secondary Volume' },
        { id: 'inspect-io', label: 'Pull Live Per-Pod I/O First' },
      ],
      userChoice: 'Throttle Cache & Stagger Compaction — ship the GitOps PR.',
    },
    prompt:
      'Caught a sustained NVMe write stall on the storage node — disk utilization hit 98% and p99 fsync latency spiked to 140 ms. Correlated VictoriaMetrics, node logs, and pod I/O: nightly Postgres compaction and log merges collided with build-cache writes on the same NVMe volume, delaying Restate journal commits. Pick how you want me to remediate:',
    steps: [
      {
        text: 'Cap build-cache write IOPS and stagger nightly Postgres maintenance windows in the cluster manifests.',
        repo: 'aerial-config',
        duration: '18s',
      },
      {
        text: 'Validate Kubernetes manifests locally and open a pull request with the I/O isolation patch.',
        repo: 'aerial-config',
        prLabel: 'PR #426 ↗',
        duration: '26s',
      },
      {
        text: 'Merge the pull request once CI checks and RoboRev review approval turn green.',
        repo: 'aerial-config',
        prLabel: 'PR #426 ↗',
        duration: '44s',
      },
      {
        text: 'Reconcile the updated manifests onto the storage node via Flux CD.',
        duration: '21s',
      },
      {
        text: 'Verify VictoriaMetrics post-deploy: NVMe utilization dropped to 28% and p99 fsync latency is under 6 ms.',
        tag: 'verified',
        duration: '19s',
      },
    ],
    stackBadges: ['Proactive Triage', 'Victoria Stack + MCP', 'Action Approval', 'Flux CD'],
    reply:
      'PR #426 is merged and reconciled via Flux CD. Storage node NVMe utilization dropped from 98% to 28%, p99 fsync latency is back under 6 ms, and Restate journal commits are healthy.',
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
        text: 'Compile each generated service and run black-box chaos suites across the system-design domains.',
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
    <div className="flex flex-col gap-6" data-testid="use-case-gallery">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Day-in-the-Life Workflows
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          What Aerial Does in Practice
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Explore how Aerial handles everyday browser, phone, and scheduling errands alongside
          autonomous code delivery, cross-repository releases, and incident triage.
        </p>
      </div>

      <Tabs.Root
        value={activeScenario.id}
        onValueChange={(value) => setActiveScenarioId(String(value))}
        className="gap-6"
      >
        {/* Compact scenario selector */}
        <Tabs.List
          activateOnFocus
          aria-label="Use cases navigation"
          className="mt-5 flex flex-wrap gap-2 border-b-0"
        >
          {USE_CASE_SCENARIOS.map((scenario) => {
            const isSelected = activeScenario.id === scenario.id;
            return (
              <Tabs.Tab
                key={scenario.id}
                value={scenario.id}
                className={cn(
                  'inline-flex h-auto items-center gap-2 rounded-full border px-[0.95rem] py-[0.55rem] text-sm font-semibold text-ink transition-[border-color,background-color,box-shadow] duration-150 ease-out hover:border-accent hover:bg-surface-elevated',
                  isSelected
                    ? 'active border-accent bg-surface-elevated shadow-[0_0_0_1px_var(--ae-accent)]'
                    : 'border-border bg-surface',
                )}
                data-testid={`usecase-tab-${scenario.id}`}
              >
                <span
                  className={cn(
                    'size-2 shrink-0 rounded-full',
                    scenario.kind === 'errand' ? 'bg-ok' : 'bg-accent',
                  )}
                  aria-hidden="true"
                />
                <span className="whitespace-nowrap">{scenario.pill}</span>
              </Tabs.Tab>
            );
          })}
        </Tabs.List>

        {/* Chat-native Discord thread card */}
        {USE_CASE_SCENARIOS.map((scenario) => (
          <Tabs.Panel
            key={scenario.id}
            value={scenario.id}
            data-testid="usecase-active-panel"
          >
            <Card
              variant="glass"
              size="md"
              className="gap-0 overflow-hidden rounded-[0.875rem] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-0 backdrop-blur-md"
            >
              {/* (a) Thread header */}
              <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border bg-surface-elevated px-4 py-3 sm:px-[1.35rem] sm:py-[0.85rem]">
                <span className="font-mono text-[0.8125rem] font-semibold text-ink">{scenario.channel}</span>
                <Badge
                  tone={scenario.kind === 'errand' ? 'ok' : 'accent'}
                  size="sm"
                  className={cn(
                    'px-[0.6rem] py-[0.2rem] font-mono text-[0.6875rem] font-bold uppercase tracking-[0.04em]',
                    scenario.kind === 'errand'
                      ? 'border-ok/32 bg-ok/14 text-ok dark:bg-ok/14'
                      : 'border-accent/32 bg-accent/14 text-accent dark:bg-accent/14',
                  )}
                >
                  {scenario.category}
                </Badge>
              </div>

              <div className="flex flex-col gap-4 px-4 py-[1.15rem] sm:gap-5 sm:px-[1.35rem] sm:py-6">
                {/* (b) Opening message: Aerial proactive alert with options OR user prompt */}
                {scenario.proactive ? (
                  <>
                    <div className="flex items-start gap-[0.85rem]">
                      <div
                        className="mt-[0.1rem] inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-accent/35 bg-accent/18 font-mono text-xs font-extrabold text-accent sm:size-[2.125rem] sm:text-[0.8125rem]"
                        aria-hidden="true"
                      >
                        A
                      </div>
                      <div className="flex min-w-0 flex-1 flex-col gap-[0.4rem]">
                        <div className="flex items-center gap-[0.45rem]">
                          <span className="text-sm font-bold text-ink">Aerial</span>
                          <Badge
                            tone="accent"
                            size="sm"
                            className="rounded border-accent/32 bg-accent/16 px-[0.4rem] py-[0.1rem] font-mono text-[0.625rem] font-bold tracking-[0.05em] text-accent dark:bg-accent/16"
                          >
                            AGENT
                          </Badge>
                          <Badge
                            tone="ok"
                            size="sm"
                            className="rounded border-ok/32 bg-ok/14 px-[0.4rem] py-[0.1rem] font-mono text-[0.625rem] font-bold tracking-[0.05em] text-ok dark:bg-ok/14"
                          >
                            {scenario.proactive.badge}
                          </Badge>
                          <span className="text-xs text-ink-muted">{scenario.proactive.meta}</span>
                        </div>
                        <div
                          className="flex flex-col gap-3 rounded-[0.625rem] border border-l-[3px] border-border border-l-accent bg-canvas px-[1.1rem] py-[0.85rem] text-[0.9375rem] leading-[1.55] text-ink"
                          data-testid="usecase-prompt"
                        >
                          <p className="m-0">{scenario.prompt}</p>
                          <div
                            className="flex flex-wrap gap-2"
                            data-testid="usecase-approval-options"
                            aria-label="Remediation options"
                          >
                            {scenario.proactive.options.map((opt) => (
                              <span
                                key={opt.id}
                                className={cn(
                                  'inline-flex items-center gap-[0.35rem] rounded-[0.45rem] border px-[0.7rem] py-[0.35rem] text-[0.78rem] font-semibold',
                                  opt.selected
                                    ? 'border-accent/55 bg-accent/16 text-ink'
                                    : 'border-border bg-surface-elevated text-ink-muted',
                                )}
                                data-testid={`usecase-option-${opt.id}`}
                              >
                                {opt.selected ? (
                                  <span className="font-extrabold text-ok" aria-hidden="true">
                                    ✓
                                  </span>
                                ) : null}
                                <span>{opt.label}</span>
                              </span>
                            ))}
                          </div>
                        </div>
                      </div>
                    </div>

                    <div className="flex items-start gap-[0.85rem]">
                      <div
                        className="mt-[0.1rem] inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-border bg-surface-elevated font-mono text-xs font-extrabold text-ink sm:size-[2.125rem] sm:text-[0.8125rem]"
                        aria-hidden="true"
                      >
                        Y
                      </div>
                      <div className="flex min-w-0 flex-1 flex-col gap-[0.4rem]">
                        <div className="flex items-center gap-[0.45rem]">
                          <span className="text-sm font-bold text-ink">You</span>
                          <span className="text-xs text-ink-muted">Selected Option</span>
                        </div>
                        <div
                          className="rounded-[0.625rem] border border-border bg-canvas px-[1.1rem] py-[0.85rem] text-[0.9375rem] leading-[1.55] text-ink"
                          data-testid="usecase-user-choice"
                        >
                          {scenario.proactive.userChoice}
                        </div>
                      </div>
                    </div>
                  </>
                ) : (
                  <div className="flex items-start gap-[0.85rem]">
                    <div
                      className="mt-[0.1rem] inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-border bg-surface-elevated font-mono text-xs font-extrabold text-ink sm:size-[2.125rem] sm:text-[0.8125rem]"
                      aria-hidden="true"
                    >
                      Y
                    </div>
                    <div className="flex min-w-0 flex-1 flex-col gap-[0.4rem]">
                      <div className="flex items-center gap-[0.45rem]">
                        <span className="text-sm font-bold text-ink">You</span>
                        <span className="text-xs text-ink-muted">Discord</span>
                      </div>
                      <div
                        className="rounded-[0.625rem] border border-border bg-canvas px-[1.1rem] py-[0.85rem] text-[0.9375rem] leading-[1.55] text-ink"
                        data-testid="usecase-prompt"
                      >
                        {scenario.prompt}
                      </div>
                    </div>
                  </div>
                )}

                {/* (c) Aerial progress-checklist embed row */}
                <div className="flex items-start gap-[0.85rem]">
                  <div
                    className="mt-[0.1rem] inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-accent/35 bg-accent/18 font-mono text-xs font-extrabold text-accent sm:size-[2.125rem] sm:text-[0.8125rem]"
                    aria-hidden="true"
                  >
                    A
                  </div>
                  <div className="flex min-w-0 flex-1 flex-col gap-[0.4rem]">
                    <div className="flex items-center gap-[0.45rem]">
                      <span className="text-sm font-bold text-ink">Aerial</span>
                      <Badge
                        tone="accent"
                        size="sm"
                        className="rounded border-accent/32 bg-accent/16 px-[0.4rem] py-[0.1rem] font-mono text-[0.625rem] font-bold tracking-[0.05em] text-accent dark:bg-accent/16"
                      >
                        AGENT
                      </Badge>
                    </div>
                    <div className="flex w-full flex-col gap-[0.9rem] rounded-[0.625rem] border border-l-4 border-border border-l-[#2D8A5A] bg-canvas px-4 py-[0.9rem] sm:px-5 sm:py-[1.1rem]">
                      <div className="flex flex-col gap-1 border-b border-border pb-[0.65rem]">
                        <div className="flex items-center gap-2">
                          <CircleCheckIcon className="size-4 shrink-0 text-ok" />
                          <span className="text-sm font-extrabold text-ink">{scenario.cardTitle}</span>
                        </div>
                        <div className="font-mono text-xs text-ink-muted">
                          Done · {scenario.steps.length} of {scenario.steps.length} completed
                        </div>
                      </div>

                      <ul className="m-0 flex list-none flex-col gap-0 p-0">
                        {scenario.steps.map((step, idx) => (
                          <li
                            key={idx}
                            className="flex flex-col gap-[0.2rem] py-[0.55rem] text-sm leading-[1.45] text-ink first:pt-0 last:pb-0 [&+&]:border-t [&+&]:border-border/45"
                            data-testid={`usecase-step-${idx}`}
                          >
                            <div className="flex items-start gap-[0.55rem]">
                              <CircleCheckIcon
                                className={cn(
                                  'usecase-step-check mt-[0.175rem] size-4 shrink-0',
                                  step.tag ? 'check-warn' : 'check-ok',
                                )}
                                tone={step.tag ? 'warn' : 'ok'}
                              />
                              <span className="min-w-0 flex-1 text-ink">
                                {step.text}
                                {step.repo ? (
                                  <span className="ml-[0.45rem] inline-block rounded border border-border bg-surface-elevated px-[0.4rem] py-[0.05rem] align-baseline font-mono text-[0.6875rem] font-semibold text-ink-muted">
                                    {step.repo}
                                  </span>
                                ) : null}
                                {step.tag ? (
                                  <span className="ml-2 inline-block rounded-full border border-warn/35 bg-warn/16 px-[0.45rem] py-[0.05rem] align-baseline font-mono text-[0.6875rem] font-bold text-warn">
                                    {step.tag}
                                  </span>
                                ) : null}
                                {step.duration ? (
                                  <span className="whitespace-nowrap italic text-ink-muted"> · {step.duration}</span>
                                ) : null}
                              </span>
                              {step.prLabel ? (
                                <span className="ml-auto inline-flex shrink-0 items-center whitespace-nowrap rounded-md border border-border bg-surface-elevated px-2 py-0.5 font-mono text-[0.6875rem] font-bold text-ink">
                                  {step.prLabel}
                                </span>
                              ) : null}
                            </div>
                          </li>
                        ))}
                      </ul>

                      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-[0.7rem]">
                        <span className="font-mono text-xs font-bold text-ok">Duration {scenario.duration}</span>
                        <div className="flex flex-wrap gap-[0.4rem]">
                          {scenario.stackBadges.map((badge, idx) => (
                            <Badge
                              key={idx}
                              tone="neutral"
                              size="sm"
                              className="rounded-md border-border bg-surface-elevated px-2 py-[0.15rem] font-mono text-[0.6875rem] font-semibold text-ink-muted"
                            >
                              {badge}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    </div>
                  </div>
                </div>

                {/* (d) Aerial separate final reply row */}
                <div className="flex items-start gap-[0.85rem]">
                  <div
                    className="mt-[0.1rem] inline-flex size-7 shrink-0 items-center justify-center rounded-full border border-accent/35 bg-accent/18 font-mono text-xs font-extrabold text-accent sm:size-[2.125rem] sm:text-[0.8125rem]"
                    aria-hidden="true"
                  >
                    A
                  </div>
                  <div className="flex min-w-0 flex-1 flex-col gap-[0.4rem]">
                    <div className="flex items-center gap-[0.45rem]">
                      <span className="text-sm font-bold text-ink">Aerial</span>
                      <Badge
                        tone="accent"
                        size="sm"
                        className="rounded border-accent/32 bg-accent/16 px-[0.4rem] py-[0.1rem] font-mono text-[0.625rem] font-bold tracking-[0.05em] text-accent dark:bg-accent/16"
                      >
                        AGENT
                      </Badge>
                    </div>
                    <div
                      className="rounded-[0.625rem] border border-ok/30 bg-ok/[0.09] px-[1.1rem] py-[0.85rem] text-[0.9375rem] leading-[1.55] text-ink"
                      data-testid="usecase-outcome"
                    >
                      {scenario.reply}
                    </div>
                  </div>
                </div>
              </div>
            </Card>
          </Tabs.Panel>
        ))}
      </Tabs.Root>
    </div>
  );
}
