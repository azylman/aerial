import { Badge, Card } from '@aerial/ui';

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
    examples: 'e.g. OpenClaw · Hermes Agent',
    greatAt: 'Chat & local scripts',
    stopsAt: 'No deployment target (local files only)',
    keepIf: 'Lightweight desktop bot',
  },
  {
    id: 'runners',
    name: 'Coding Agents',
    examples: 'e.g. Devin · Claude Code',
    greatAt: 'Single-repo PR drafts',
    stopsAt: 'Live deploys & ongoing ops',
    keepIf: 'Ad-hoc PR generation',
  },
  {
    id: 'homelab',
    name: 'Homelab & GitOps',
    examples: 'e.g. Coolify · home-ops',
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
    <div className="flex flex-col gap-0" data-testid="comparison-matrix">
      <div className="mb-6">
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Closing the Loop
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Other tools stop halfway. Aerial closes the loop.
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Most setups duct-tape a personal assistant, a coding agent, and a cluster—leaving you to bridge the gaps.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-5 min-[961px]:grid-cols-3" data-testid="comparison-category-grid">
        {CATEGORY_BOUNDARIES.map((cat) => (
          <Card
            key={cat.id}
            variant="glass"
            size="md"
            role="article"
            className="gap-0 overflow-hidden rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-0 backdrop-blur-md"
            data-testid={`comparison-category-${cat.id}`}
          >
            <header className="border-b border-border bg-surface-elevated px-5 pt-5 pb-4 text-center">
              <h3 className="m-0 text-[1.0625rem] font-bold leading-[1.3] text-ink">{cat.name}</h3>
              <p className="mt-[0.35rem] mb-0 font-mono text-xs leading-[1.4] text-ink-muted">{cat.examples}</p>
            </header>

            <div className="flex flex-1 flex-col">
              <div className="flex min-w-0 items-start gap-2.5 border-b border-border px-[1.125rem] py-[0.875rem]">
                <svg
                  className="mt-0.5 size-[1.125rem] shrink-0 text-ok"
                  viewBox="0 0 20 20"
                  fill="none"
                  aria-hidden="true"
                >
                  <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.75" />
                  <path
                    d="M6.75 10.25L9 12.5L13.5 7.75"
                    stroke="currentColor"
                    strokeWidth="1.75"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
                <p className="m-0 min-w-0 text-sm leading-[1.45] text-ink">
                  <strong className="font-semibold text-ink">Great at:</strong> {cat.greatAt}
                </p>
              </div>

              <div className="flex min-w-0 items-start gap-2.5 border-b border-border px-[1.125rem] py-[0.875rem]">
                <svg
                  className="mt-0.5 size-[1.125rem] shrink-0 text-warn"
                  viewBox="0 0 20 20"
                  fill="none"
                  aria-hidden="true"
                >
                  <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.75" />
                  <path d="M5.5 14.5L14.5 5.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
                </svg>
                <p className="m-0 min-w-0 text-sm leading-[1.45] text-ink">
                  <strong className="font-semibold text-ink">Stops at:</strong> {cat.stopsAt}
                </p>
              </div>

              <div className="mt-auto flex min-w-0 items-center gap-2.5 bg-surface-elevated px-[1.125rem] py-[0.875rem]">
                <Badge tone="neutral" size="sm" className="shrink-0 bg-surface px-2 py-[0.15rem] text-xs font-semibold text-ink-muted">
                  Keep if:
                </Badge>
                <span className="min-w-0 text-[0.8125rem] leading-[1.4] text-ink-muted">{cat.keepIf}</span>
              </div>
            </div>
          </Card>
        ))}
      </div>

      <div className="flex items-center justify-center leading-none text-accent" aria-hidden="true">
        <svg className="hidden h-11 w-full min-[961px]:block" viewBox="0 0 900 44" preserveAspectRatio="none">
          <path d="M 150 0 V 18 Q 150 24 156 24 H 444 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 450 0 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 750 0 V 18 Q 750 24 744 24 H 456 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 444 34 L 450 41 L 456 34" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        <svg className="block h-8 w-6 min-[961px]:hidden" viewBox="0 0 24 32">
          <path d="M 12 0 V 27" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 7 22 L 12 28 L 17 22" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </div>

      <Card
        variant="glass"
        size="md"
        className="gap-0 overflow-hidden rounded-xl border-[0.5px] border-accent/45 bg-[var(--ae-glass-card)] p-0 backdrop-blur-md"
        data-testid="comparison-aerial-loop"
      >
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3 border-b border-border bg-accent/[0.09] px-[1.125rem] py-[1.125rem] min-[601px]:px-6">
          <Badge
            tone="accent"
            size="md"
            className="border-transparent bg-accent px-[0.7rem] py-1 font-mono text-xs font-bold tracking-[0.04em] text-canvas dark:bg-accent"
          >
            AERIAL · CLOSED-LOOP
          </Badge>
          <h3 className="m-0 min-w-0 text-lg font-bold leading-[1.35] text-ink">
            One self-hosted agent for everyday tasks and your own apps, covering the full software-development lifecycle
          </h3>
        </div>

        <ol className="m-0 grid list-none grid-cols-1 gap-3 p-[1.125rem] min-[601px]:grid-cols-2 min-[601px]:px-6 min-[601px]:py-[1.375rem] min-[961px]:grid-cols-4">
          {AERIAL_LOOP_STAGES.map((stage, idx) => (
            <li key={stage.step} className="flex min-w-0 items-center gap-2" data-testid={`comparison-loop-stage-${stage.step}`}>
              <div className="flex h-full min-w-0 flex-1 items-start gap-3 rounded-lg border border-border bg-surface-elevated p-[0.875rem]">
                <span
                  className="inline-flex size-[1.625rem] shrink-0 items-center justify-center rounded-full border border-accent/45 bg-accent/16 font-mono text-xs font-bold text-accent"
                  aria-hidden="true"
                >
                  {stage.step}
                </span>
                <div className="flex min-w-0 flex-col gap-[0.2rem]">
                  <div className="text-[0.9375rem] font-bold leading-[1.3] text-ink">{stage.title}</div>
                  <p className="m-0 text-[0.8125rem] leading-[1.4] text-ink-muted">{stage.detail}</p>
                </div>
              </div>
              {idx < AERIAL_LOOP_STAGES.length - 1 && (
                <svg className="hidden size-[1.125rem] shrink-0 text-ink-muted min-[961px]:block" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                  <path
                    d="M4 10H15M15 10L10.5 5.5M15 10L10.5 14.5"
                    stroke="currentColor"
                    strokeWidth="1.75"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
              )}
            </li>
          ))}
        </ol>

        <div
          className="border-t border-ok/25 bg-ok/10 px-[1.125rem] py-[0.8rem] text-center font-mono text-[0.8125rem] font-semibold leading-[1.45] text-ok min-[601px]:px-6"
          data-testid="comparison-aerial-footer"
        >
          Self-hosted on Kubernetes · Crash-safe durable state · Read-only mounts &amp; secret scanning
        </div>
      </Card>
    </div>
  );
}
