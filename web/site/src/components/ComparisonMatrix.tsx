import { Badge, Banner, Card, Heading, Icon, IconBadge, Separator, Text } from '@aerial/ui';

export interface CategoryBoundary {
  id: string;
  name: string;
  examples: string;
  greatAt: string;
  stopsAt: string;
  keepIf: string;
}

export interface AerialLoopStage {
  step: number;
  title: string;
  detail: string;
}

export const CATEGORY_BOUNDARIES: readonly CategoryBoundary[] = [
  {
    id: 'agents',
    name: 'Personal AI Agents',
    examples: 'e.g. OpenClaw, Hermes Agent',
    greatAt: 'Chat & local scripts',
    stopsAt: 'No deployment target (local files only)',
    keepIf: 'Lightweight desktop bot',
  },
  {
    id: 'runners',
    name: 'Coding Agents',
    examples: 'e.g. Devin, Claude Code',
    greatAt: 'Single-repo PR drafts',
    stopsAt: 'Live deploys & ongoing ops',
    keepIf: 'Ad-hoc PR generation',
  },
  {
    id: 'homelab',
    name: 'Homelab & GitOps',
    examples: 'e.g. Coolify, home-ops',
    greatAt: 'Running clusters & alerts',
    stopsAt: 'Bring your own code & triage',
    keepIf: 'Manual-only infra',
  },
];

export const AERIAL_LOOP_STAGES: readonly AerialLoopStage[] = [
  {
    step: 1,
    title: 'Assist & Remember',
    detail: 'Chat, voice, phone & long-term memory',
  },
  {
    step: 2,
    title: 'Automate & Run',
    detail: 'Web errands, schedules & event watches',
  },
  {
    step: 3,
    title: 'Build & Ship',
    detail: 'Multi-part features, continuous deploy & CI auto-fix',
  },
  {
    step: 4,
    title: 'Observe & Guard',
    detail: 'Unified telemetry, push proxy & secret scan',
  },
];

export function ComparisonMatrix() {
  return (
    <div className="flex min-w-0 flex-col gap-0" data-testid="comparison-matrix">
      <div className="mb-6">
        <Text as="div" size="sm" tone="accent" weight="semibold" className="mb-2">
          Closing the Loop
        </Text>
        <Heading level={2} id="heading-comparison" size="3xl" className="mb-3">
          Other tools stop halfway. Aerial closes the loop.
        </Heading>
        <Text size="base" tone="muted" className="mb-8 max-w-3xl">
          Most setups duct-tape a personal assistant, a coding agent, and a cluster—leaving you to bridge the gaps.
        </Text>
      </div>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3" data-testid="comparison-category-grid">
        {CATEGORY_BOUNDARIES.map((cat) => (
          <Card
            key={cat.id}
            padding="none"
            render={<article />}
            data-testid={`comparison-category-${cat.id}`}
          >
            <div className="bg-surface-elevated px-5 pt-5 pb-4 text-center">
              <Heading level={3} size="md" className="m-0">{cat.name}</Heading>
              <Text size="xs" tone="muted" className="mt-1.5 mb-0">{cat.examples}</Text>
            </div>
            <Separator />

            <div className="flex flex-1 flex-col">
              <div className="flex min-w-0 items-start gap-2.5 px-5 py-3.5">
                <span className="mt-0.5 inline-flex shrink-0 text-ok" aria-hidden="true">
                  <Icon name="check-circle" size={18} />
                </span>
                <Text size="sm" className="m-0 min-w-0">
                  <Text as="strong" size="sm" weight="semibold">Great at:</Text> {cat.greatAt}
                </Text>
              </div>
              <Separator />

              <div className="flex min-w-0 items-start gap-2.5 px-5 py-3.5">
                <span className="mt-0.5 inline-flex shrink-0 text-warn" aria-hidden="true">
                  <Icon name="ban" size={18} />
                </span>
                <Text size="sm" className="m-0 min-w-0">
                  <Text as="strong" size="sm" weight="semibold">Stops at:</Text> {cat.stopsAt}
                </Text>
              </div>
              <Separator />

              <div className="mt-auto flex min-w-0 items-center gap-2.5 bg-surface-elevated px-5 py-3.5">
                <Badge tone="neutral" className="shrink-0">
                  Keep if:
                </Badge>
                <Text as="span" size="sm" tone="muted" className="min-w-0">{cat.keepIf}</Text>
              </div>
            </div>
          </Card>
        ))}
      </div>

      <div className="relative flex items-center justify-center leading-none text-accent" aria-hidden="true">
        <svg className="hidden h-11 w-full lg:block" viewBox="0 0 900 44" preserveAspectRatio="none" focusable="false">
          <path d="M 150 0 V 18 Q 150 24 156 24 H 444 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
          <path d="M 450 0 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
          <path d="M 750 0 V 18 Q 750 24 744 24 H 456 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
        </svg>
        <span className="pointer-events-none absolute bottom-0 hidden lg:inline-flex">
          <Icon name="chevron-down" size={16} />
        </span>
        <span className="block lg:hidden">
          <Icon name="arrow-down" size={24} />
        </span>
      </div>

      <Card
        padding="none"
        selected
        data-testid="comparison-aerial-loop"
      >
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3 bg-surface-elevated p-4 sm:px-6">
          <Badge
            tone="accent"
          >
            Aerial Closed-Loop
          </Badge>
          <Heading level={3} size="lg" className="m-0 min-w-0">
            One self-hosted agent for everyday tasks and your own apps, covering the full software-development lifecycle
          </Heading>
        </div>
        <Separator />

        <ol role="list" className="m-0 grid list-none grid-cols-1 gap-3 p-4 sm:grid-cols-2 sm:px-6 sm:py-6 lg:grid-cols-4 lg:gap-7">
          {AERIAL_LOOP_STAGES.map((stage, idx) => (
            <li key={stage.step} className="relative flex min-w-0 items-stretch" data-testid={`comparison-loop-stage-${stage.step}`}>
              <Card
                variant="recessed"
                className="h-full min-w-0 flex-1 flex-row items-start gap-3"
              >
                <IconBadge tone="accent" size="sm">
                  <Text as="span" size="xs" tone="accent" weight="bold" mono>{stage.step}</Text>
                </IconBadge>
                <div className="flex min-w-0 flex-col gap-1">
                  <Text as="div" size="base" weight="bold">{stage.title}</Text>
                  <Text size="sm" tone="muted" className="m-0">{stage.detail}</Text>
                </div>
              </Card>
              {idx < AERIAL_LOOP_STAGES.length - 1 && (
                <span
                  aria-hidden="true"
                  className="pointer-events-none absolute top-1/2 -right-5.5 hidden -translate-y-1/2 text-ink-muted lg:inline-flex"
                >
                  <Icon name="arrow-right" size={16} />
                </span>
              )}
            </li>
          ))}
        </ol>

        <div className="px-4 pb-4 sm:px-6">
          <Banner
            tone="ok"
            icon={null}
            role="note"
            className="text-center"
            data-testid="comparison-aerial-footer"
          >
            Self-hosted on Kubernetes, with crash-safe durable state, read-only mounts, and secret scanning
          </Banner>
        </div>
      </Card>
    </div>
  );
}
