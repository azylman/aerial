import { useState } from 'react';
import { Badge, Banner, Card, Heading, Icon, IconBadge, Separator, StatusDot, Tabs, Text, cn } from '@aerial/ui';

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
  threadTitle: string;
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
    channel: '#errands',
    threadTitle: 'City Permit Follow-Up',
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
    channel: '#errands',
    threadTitle: 'Espresso Bean Reorder',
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
    channel: '#errands',
    threadTitle: 'Backordered Item Restocked',
    cardTitle: 'Backorder Restock Checkout',
    duration: '1m 04s',
    category: 'Everyday AI Agent',
    proactive: {
      badge: 'Proactive',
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
    channel: '#dev',
    threadTitle: 'Quiet #ops Channel',
    cardTitle: 'Quiet #ops Channel',
    duration: '2m 14s',
    category: 'Cross-pillar: Agent + Factory',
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
        prLabel: 'PR #412',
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
        prLabel: 'PR #412',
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
    channel: '#dev',
    threadTitle: 'Zero-to-Live Homelab App',
    cardTitle: 'Zero-to-Live Homelab App',
    duration: '6m 42s',
    category: 'Cross-pillar: Agent + Factory + Platform',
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
        prLabel: 'PR #418',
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
        prLabel: 'PR #419',
        duration: '2m 20s',
      },
      {
        text: 'Wire OpenTelemetry metrics and expose the service on the LAN gateway.',
        repo: 'aerial-config',
        prLabel: 'PR #420',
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
    channel: '#ops',
    threadTitle: 'Storage Node Disk I/O Stall',
    cardTitle: 'Disk I/O Remediation',
    duration: '2m 08s',
    category: 'Cross-pillar: Platform + Factory',
    proactive: {
      badge: 'Proactive',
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
        prLabel: 'PR #426',
        duration: '26s',
      },
      {
        text: 'Merge the pull request once CI checks and RoboRev review approval turn green.',
        repo: 'aerial-config',
        prLabel: 'PR #426',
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
    channel: '#dev',
    threadTitle: 'RRSI Skill Evolution Loop',
    cardTitle: 'RRSI Skill Evolution Loop',
    duration: '8m 15s',
    category: 'Cross-pillar: Agent + Factory + Platform',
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
        prLabel: 'PR #431',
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
  return (
    <span
      data-step-tone={tone}
      className={cn('inline-flex shrink-0', tone === 'warn' ? 'text-warn' : 'text-ok', className)}
    >
      <Icon name="check-circle" size={16} />
    </span>
  );
}

const DEFAULT_SCENARIO: UseCaseScenario = USE_CASE_SCENARIOS[0]!;

export function UseCaseGallery() {
  const [activeScenarioId, setActiveScenarioId] = useState<string>(DEFAULT_SCENARIO.id);

  const activeScenario =
    USE_CASE_SCENARIOS.find((s) => s.id === activeScenarioId) ?? DEFAULT_SCENARIO;

  return (
    <div className="flex min-w-0 flex-col gap-6" data-testid="use-case-gallery">
      <div>
        <Text as="div" size="sm" tone="accent" weight="semibold" className="mb-2">
          Day-in-the-Life Workflows
        </Text>
        <Heading level={2} id="heading-use-cases" size="3xl" className="mb-3">
          What Aerial Does in Practice
        </Heading>
        <Text size="base" tone="muted" className="mb-2 max-w-3xl">
          Explore how Aerial handles everyday browser, phone, and scheduling errands alongside
          autonomous code delivery, cross-repository releases, and incident triage.
        </Text>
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
          className="max-w-full overflow-x-auto overscroll-x-contain"
        >
          {USE_CASE_SCENARIOS.map((scenario) => (
            <Tabs.Tab
              key={scenario.id}
              value={scenario.id}
              data-testid={`usecase-tab-${scenario.id}`}
            >
              <StatusDot
                tone={scenario.kind === 'errand' ? 'ok' : 'accent'}
              />
              <span className="whitespace-nowrap">{scenario.pill}</span>
            </Tabs.Tab>
          ))}
          <Tabs.Indicator />
        </Tabs.List>

        {/* Chat-native Discord thread card */}
        {USE_CASE_SCENARIOS.map((scenario) => (
          <Tabs.Panel
            key={scenario.id}
            value={scenario.id}
            data-testid="usecase-active-panel"
          >
            <Card
              padding="none"
            >
              {/* (a) Thread header */}
              <div className="flex flex-wrap items-center justify-between gap-3 bg-surface-elevated px-4 py-3 sm:px-5 sm:py-3.5">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Text as="span" size="sm" weight="semibold" mono className="min-w-0 break-words">{scenario.channel}</Text>
                  <Text as="span" size="sm" tone="muted" className="min-w-0 break-words">{scenario.threadTitle}</Text>
                </div>
                <Badge
                  tone={scenario.kind === 'errand' ? 'ok' : 'accent'}
                >
                  {scenario.category}
                </Badge>
              </div>
              <Separator />

              <div className="flex flex-col divide-y divide-border px-4 py-4 sm:px-5 sm:py-5">
                {/* (b) Opening message: Aerial proactive alert with options OR user prompt */}
                {scenario.proactive ? (
                  <>
                    <div className="flex items-start gap-3.5 py-4 first:pt-0 last:pb-0 sm:py-5 sm:first:pt-0 sm:last:pb-0">
                      <IconBadge
                        tone="accent"
                        size="sm"
                        className="mt-0.5"
                        aria-hidden="true"
                      >
                        <Text as="span" size="xs" tone="accent" weight="bold">A</Text>
                      </IconBadge>
                      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <Text as="span" size="sm" weight="bold">Aerial</Text>
                          <Badge tone="accent">
                            Agent
                          </Badge>
                          <Badge tone="ok">
                            {scenario.proactive.badge}
                          </Badge>
                          <Text as="span" size="xs" tone="muted">{scenario.proactive.meta}</Text>
                        </div>
                        <div
                          className="flex min-w-0 flex-col gap-3 border-l-2 border-accent bg-canvas px-4 py-3"
                          data-testid="usecase-prompt"
                        >
                          <Text size="base" className="m-0">{scenario.prompt}</Text>
                          <div
                            className="flex flex-wrap gap-2"
                            role="group"
                            data-testid="usecase-approval-options"
                            aria-label="Action options"
                          >
                            {scenario.proactive.options.map((opt) => (
                              <Badge
                                key={opt.id}
                                tone={opt.selected ? 'accent' : 'neutral'}
                                data-testid={`usecase-option-${opt.id}`}
                                className="max-w-full whitespace-normal text-left"
                              >
                                {opt.selected ? (
                                  <>
                                    <span className="inline-flex shrink-0 text-ok" aria-hidden="true">
                                      <Icon name="check" size={12} />
                                    </span>
                                    <span className="sr-only">Selected: </span>
                                  </>
                                ) : null}
                                <span className="min-w-0 break-words">{opt.label}</span>
                              </Badge>
                            ))}
                          </div>
                        </div>
                      </div>
                    </div>

                    <div className="flex items-start gap-3.5 py-4 first:pt-0 last:pb-0 sm:py-5 sm:first:pt-0 sm:last:pb-0">
                      <IconBadge
                        tone="neutral"
                        size="sm"
                        className="mt-0.5"
                        aria-hidden="true"
                      >
                        <Text as="span" size="xs" tone="muted" weight="bold">Y</Text>
                      </IconBadge>
                      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                        <div className="flex items-center gap-2">
                          <Text as="span" size="sm" weight="bold">You</Text>
                          <Text as="span" size="xs" tone="muted">Selected Option</Text>
                        </div>
                        <div
                          className="flex min-w-0 flex-col gap-2 bg-canvas px-4 py-3"
                          data-testid="usecase-user-choice"
                        >
                          <Text size="base" className="m-0">
                            {scenario.proactive.userChoice}
                          </Text>
                        </div>
                      </div>
                    </div>
                  </>
                ) : (
                  <div className="flex items-start gap-3.5 py-4 first:pt-0 last:pb-0 sm:py-5 sm:first:pt-0 sm:last:pb-0">
                    <IconBadge
                      tone="neutral"
                      size="sm"
                      className="mt-0.5"
                      aria-hidden="true"
                    >
                      <Text as="span" size="xs" tone="muted" weight="bold">Y</Text>
                    </IconBadge>
                    <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                      <div className="flex items-center gap-2">
                        <Text as="span" size="sm" weight="bold">You</Text>
                        <Text as="span" size="xs" tone="muted">Discord</Text>
                      </div>
                      <div
                        className="flex min-w-0 flex-col gap-2 bg-canvas px-4 py-3"
                        data-testid="usecase-prompt"
                      >
                        <Text size="base" className="m-0">
                          {scenario.prompt}
                        </Text>
                      </div>
                    </div>
                  </div>
                )}

                {/* (c) Aerial progress-checklist embed row */}
                <div className="flex items-start gap-3.5 py-4 first:pt-0 last:pb-0 sm:py-5 sm:first:pt-0 sm:last:pb-0">
                  <IconBadge
                    tone="accent"
                    size="sm"
                    className="mt-0.5"
                    aria-hidden="true"
                  >
                    <Text as="span" size="xs" tone="accent" weight="bold">A</Text>
                  </IconBadge>
                  <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <div className="flex items-center gap-2">
                      <Text as="span" size="sm" weight="bold">Aerial</Text>
                      <Badge tone="accent">
                        Agent
                      </Badge>
                    </div>
                    <div className="flex w-full min-w-0 flex-col gap-3.5 border-l-2 border-accent bg-canvas px-4 py-3.5">
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center gap-2">
                          <CircleCheckIcon />
                          <Text as="span" size="sm" weight="bold">{scenario.cardTitle}</Text>
                        </div>
                        <Text as="div" size="xs" tone="muted" tabular>
                          Done — {scenario.steps.length} of {scenario.steps.length} completed
                        </Text>
                      </div>
                      <Separator />

                      <ul className="m-0 flex list-none flex-col divide-y divide-border p-0">
                        {scenario.steps.map((step, idx) => (
                          <li
                            key={idx}
                            className="flex flex-col gap-1 py-2 first:pt-0 last:pb-0"
                            data-testid={`usecase-step-${idx}`}
                          >
                            <div className="flex items-start gap-2">
                              <CircleCheckIcon
                                className="mt-0.5"
                                tone={step.tag ? 'warn' : 'ok'}
                              />
                              <Text as="span" size="sm" className="min-w-0 flex-1 break-words">
                                {step.text}
                                {step.repo ? (
                                  <span className="ml-2 inline-flex align-middle">
                                    <Badge tone="neutral">{step.repo}</Badge>
                                  </span>
                                ) : null}
                                {step.tag ? (
                                  <span className="ml-2 inline-flex align-middle">
                                    <Badge tone="warn">{step.tag}</Badge>
                                  </span>
                                ) : null}
                                {step.duration ? (
                                  <Text as="span" size="xs" tone="muted" mono tabular className="ml-1.5 whitespace-nowrap">
                                    ({step.duration})
                                  </Text>
                                ) : null}
                              </Text>
                              {step.prLabel ? (
                                <span className="ml-auto shrink-0">
                                  <Badge tone="neutral">
                                    <span>{step.prLabel}</span>
                                    <Icon name="arrow-up-right" size={12} />
                                  </Badge>
                                </span>
                              ) : null}
                            </div>
                          </li>
                        ))}
                      </ul>

                      <Separator />
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <Text as="span" size="xs" tone="ok" weight="semibold" tabular>
                          Duration{' '}
                          <Text as="span" size="xs" tone="ok" weight="bold" mono tabular>{scenario.duration}</Text>
                        </Text>
                        <div className="flex flex-wrap gap-1.5">
                          {scenario.stackBadges.map((badge, idx) => (
                            <Badge key={idx} tone="neutral">
                              {badge}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    </div>
                  </div>
                </div>

                {/* (d) Aerial separate final reply row */}
                <div className="flex items-start gap-3.5 py-4 first:pt-0 last:pb-0 sm:py-5 sm:first:pt-0 sm:last:pb-0">
                  <IconBadge
                    tone="accent"
                    size="sm"
                    className="mt-0.5"
                    aria-hidden="true"
                  >
                    <Text as="span" size="xs" tone="accent" weight="bold">A</Text>
                  </IconBadge>
                  <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <div className="flex items-center gap-2">
                      <Text as="span" size="sm" weight="bold">Aerial</Text>
                      <Badge tone="accent">
                        Agent
                      </Badge>
                    </div>
                    <Banner
                      tone="ok"
                      role="note"
                      icon={null}
                      data-testid="usecase-outcome"
                    >
                      <Text size="base" className="m-0">{scenario.reply}</Text>
                    </Banner>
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
