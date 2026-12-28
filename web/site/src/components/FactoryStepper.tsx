import { useState, type ReactNode } from 'react';
import { Badge, Button, Card, Tabs, cn } from '@aerial/ui';

export interface FactoryStage {
  id: number;
  title: string;
  subtitle: string;
  component: string;
  whatHappens: readonly string[];
  guardrails: readonly string[];
}

export const FACTORY_STAGES: readonly FactoryStage[] = [
  {
    id: 1,
    title: 'Shared Task List',
    subtitle: 'Dependency-aware backlog and atomic agent claims',
    component: 'Vikunja + PostgreSQL 19',
    whatHappens: [
      'Worker agents claim ready tasks atomically from a shared dependency graph.',
      'Hybrid text and vector search (pgvector) matches related epics, bugs, and prior context.',
      'Out-of-scope findings park back into the task list without losing lineage across sessions.',
    ],
    guardrails: [
      'Atomic claims prevent two workers from editing the same task.',
      'Backlog state and dependency links survive daemon restarts and session rotations.',
    ],
  },
  {
    id: 2,
    title: 'Isolated Branch & Pre-PR Review',
    subtitle: 'Disposable worktrees, domain skills, and parallel pre-PR audits',
    component: 'Worktrees + Engineering Skills + Review Panel',
    whatHappens: [
      'Workers load domain skills for Go, system design, React UI, MCP, and docs in a disposable clone.',
      'A parallel subagent panel audits architecture, security, and test coverage before any push.',
      'Local lint, build, and test checks must pass before the worker opens a pull request.',
    ],
    guardrails: [
      'Live cluster repositories stay mounted strictly read-only.',
      'Secrets are scrubbed from child-process environments before any agent spawns.',
    ],
  },
  {
    id: 3,
    title: 'Parallel Multi-PR Pipeline',
    subtitle: 'Durable cross-repo orchestration with live steering',
    component: 'Restate + NATS JetStream',
    whatHappens: [
      'Build orchestration skills fan large features into dependency-ordered pull requests across repositories.',
      'Restate virtual objects coordinate parallel worker agents and allow live steering mid-build.',
      'Pull request events automatically start downstream chunks as soon as upstream PRs merge.',
    ],
    guardrails: [
      'Durable workflow state prevents duplicate chunk runs across pod restarts.',
      'Replay-safe execution resumes in-flight builds without manual operator handoffs.',
    ],
  },
  {
    id: 4,
    title: 'CI & Adversarial Review',
    subtitle: 'Automated test suites and an independent code review panel',
    component: 'GitHub Actions + RoboRev',
    whatHappens: [
      'GitHub Actions runs unit tests, coverage gates, and declarative schema linting on every pull request.',
      'An independent CI code review panel inspects the diff for bugs, regressions, and policy gaps.',
      'Green status checks and review approval authorize automatic squash-merge.',
    ],
    guardrails: [
      'Branch protection rulesets enforce required status checks on every repository.',
      'Image publishing and secret-bearing jobs stay restricted to same-repo branches and main.',
    ],
  },
  {
    id: 5,
    title: 'Continuous Deployment & Self-Healing',
    subtitle: 'Automatic GitOps rollout on merge or autonomous branch repair',
    component: 'Webhooks + Flux + Restate',
    whatHappens: [
      'Merged pull requests update image tags and trigger an immediate cluster rollout.',
      'When CI or review fails, webhooks wake a worker with the failure logs and file coordinates.',
      'The worker patches the branch in an isolated worktree and pushes a verified fix automatically.',
    ],
    guardrails: [
      'Zero plaintext tokens are written to disk or exposed in deployment logs.',
      'Last Known Good Configuration stays active in memory if a bad config ever lands.',
    ],
  },
];

const STAGE_ICONS: Readonly<Record<number, ReactNode>> = {
  1: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <line x1="8" y1="9" x2="16" y2="9" />
      <line x1="8" y1="13" x2="16" y2="13" />
      <line x1="8" y1="17" x2="12" y2="17" />
    </svg>
  ),
  2: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="6" cy="6" r="3" />
      <circle cx="18" cy="18" r="3" />
      <path d="M6 9v6a3 3 0 0 0 3 3h6" />
      <path d="M18 15V9a3 3 0 0 0-3-3h-3" />
    </svg>
  ),
  3: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />
    </svg>
  ),
  4: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
      <polyline points="9 12 11 14 15 10" />
    </svg>
  ),
  5: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="23 4 23 10 17 10" />
      <polyline points="1 20 1 14 7 14" />
      <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
    </svg>
  ),
};

const LOOP_ICON: ReactNode = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="23 4 23 10 17 10" />
    <polyline points="1 20 1 14 7 14" />
    <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
  </svg>
);

export function FactoryStepper() {
  const [activeStageId, setActiveStageId] = useState<number>(1);
  const [remediationMode, setRemediationMode] = useState<boolean>(false);

  const currentStage = FACTORY_STAGES.find((s) => s.id === activeStageId) ?? FACTORY_STAGES[0]!;

  const handleNext = () => {
    setActiveStageId((prev) => Math.min(prev + 1, FACTORY_STAGES.length));
  };

  const handlePrev = () => {
    setActiveStageId((prev) => Math.max(prev - 1, 1));
  };

  return (
    <div className="flex flex-col gap-6" data-testid="factory-stepper">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Software Factory · Continuous CI/CD Pipeline
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Autonomous Software Factory
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Every change Aerial authors—from a new homelab service or sidecar to a config update—moves through the same
          five-stage CI/CD pipeline from shared task list to live Flux rollout on your cluster, with automatic branch repair when CI or review fails.
        </p>

        <div className="mt-2 flex flex-wrap gap-4">
          <Button
            type="button"
            variant="secondary"
            size="md"
            className={cn(
              'h-auto rounded-lg border border-border bg-surface px-6 py-3 text-base font-bold text-ink hover:border-accent hover:bg-surface-elevated hover:text-accent',
              remediationMode && 'border-accent bg-accent/15 text-accent hover:bg-accent/15',
            )}
            onClick={() => setRemediationMode(!remediationMode)}
            data-testid="toggle-remediation"
            aria-pressed={remediationMode}
          >
            {LOOP_ICON}
            <span>{remediationMode ? 'Hide Self-Healing Loop' : 'Show Self-Healing Loop'}</span>
          </Button>
          <a
            href="#skill-refinement"
            className="inline-flex items-center gap-2 rounded-lg border border-border bg-surface px-6 py-3 font-bold text-ink no-underline transition-[background-color,border-color,color] duration-150 ease-out hover:border-accent hover:bg-surface-elevated hover:text-accent hover:no-underline"
            data-testid="factory-skills-link"
          >
            <span>Explore 8 Engineering Skills ↓</span>
          </a>
        </div>
      </div>

      {/* Remediation Flow Callout Banner */}
      {remediationMode ? (
        <Card
          variant="glass"
          size="md"
          className="flex-row gap-4 rounded-xl border-[0.5px] border-accent bg-[linear-gradient(135deg,rgb(var(--ae-accent-rgb)/0.1),rgb(var(--ae-info-rgb)/0.1))] p-4 backdrop-blur-md sm:px-6 sm:py-5"
          data-testid="remediation-banner"
        >
          <div
            className="inline-flex size-[38px] shrink-0 items-center justify-center rounded-lg border border-accent/35 bg-accent/14 text-accent"
            aria-hidden="true"
          >
            {STAGE_ICONS[5]}
          </div>
          <div className="min-w-0 flex-1">
            <h3 className="mb-[0.35rem] text-[1.0625rem] font-bold text-ink">Autonomous Self-Healing Loop</h3>
            <p className="text-sm leading-[1.55] text-ink">
              When CI or the code review panel flags an issue, a webhook wakes a worker with the failure logs to patch
              the branch, re-run checks, and roll out via Flux automatically.
            </p>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Badge tone="danger" size="sm" className="rounded border-danger bg-danger/15 px-[0.6rem] py-1 font-mono text-xs font-bold text-danger dark:bg-danger/15">
                CI / Review Fails
              </Badge>
              <span className="text-ink-muted" aria-hidden="true">➔</span>
              <Badge tone="info" size="sm" className="rounded border-info bg-info/15 px-[0.6rem] py-1 font-mono text-xs font-bold text-info dark:bg-info/15">
                Webhook Wake
              </Badge>
              <span className="text-ink-muted" aria-hidden="true">➔</span>
              <Badge tone="warn" size="sm" className="rounded border-warn bg-warn/15 px-[0.6rem] py-1 font-mono text-xs font-bold text-warn dark:bg-warn/15">
                Isolated Fix
              </Badge>
              <span className="text-ink-muted" aria-hidden="true">➔</span>
              <Badge tone="accent" size="sm" className="rounded border-accent bg-accent/15 px-[0.6rem] py-1 font-mono text-xs font-bold text-accent dark:bg-accent/15">
                Auto Re-Verify
              </Badge>
              <span className="text-ink-muted" aria-hidden="true">➔</span>
              <Badge tone="ok" size="sm" className="rounded border-ok bg-ok/15 px-[0.6rem] py-1 font-mono text-xs font-bold text-ok dark:bg-ok/15">
                Flux Rollout
              </Badge>
            </div>
          </div>
        </Card>
      ) : null}

      {/* Stepper Progress Bar & Details */}
      <Tabs.Root
        value={String(activeStageId)}
        onValueChange={(value) => setActiveStageId(Number(value))}
        className="gap-6"
      >
        <Tabs.List
          activateOnFocus
          aria-label="Software Factory Stages"
          className="grid grid-cols-[repeat(auto-fit,minmax(180px,1fr))] items-stretch gap-3 border-b-0"
        >
          {FACTORY_STAGES.map((stage) => {
            const isActive = stage.id === activeStageId;
            const isDone = stage.id < activeStageId;

            return (
              <Tabs.Tab
                key={stage.id}
                value={String(stage.id)}
                className={cn(
                  'h-auto justify-start gap-3 whitespace-normal rounded-lg border-[0.5px] px-4 py-3 text-left shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md transition-[border-color,background-color,box-shadow] duration-150 ease-out hover:border-accent hover:bg-surface-elevated focus-visible:ring-offset-2 focus-visible:ring-offset-canvas',
                  isActive
                    ? 'active border-accent bg-surface-elevated shadow-[inset_0_-2px_0_var(--ae-accent)]'
                    : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)]',
                )}
                data-testid={`stage-btn-${stage.id}`}
              >
                <div
                  className={cn(
                    'flex size-7 shrink-0 items-center justify-center rounded-full border font-mono text-[0.8125rem] font-extrabold',
                    isActive
                      ? 'border-accent bg-accent text-canvas'
                      : isDone
                        ? 'border-ok bg-ok text-canvas'
                        : 'border-border bg-canvas text-ink',
                  )}
                  aria-hidden="true"
                >
                  {isDone ? '✓' : stage.id}
                </div>
                <div className="flex min-w-0 flex-col gap-[0.15rem]">
                  <span className="font-mono text-[0.6875rem] font-bold text-ink-muted">STAGE {stage.id}</span>
                  <span className="text-[0.8125rem] font-semibold leading-[1.25] text-ink">{stage.title}</span>
                </div>
              </Tabs.Tab>
            );
          })}
        </Tabs.List>

        {/* Stage Inspection Details Card */}
        <Tabs.Panel
          value={String(currentStage.id)}
          data-testid="stage-detail-content"
        >
          <Card
            variant="glass"
            size="md"
            className="gap-7 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md sm:p-8"
          >
            <div className="flex flex-wrap items-start justify-between gap-6">
              <div className="flex items-center gap-4">
                <span
                  className="inline-flex size-11 shrink-0 items-center justify-center rounded-[0.625rem] border border-accent/35 bg-accent/12 text-accent"
                  aria-hidden="true"
                >
                  {STAGE_ICONS[currentStage.id]}
                </span>
                <div>
                  <span className="font-mono text-xs font-bold text-accent">{currentStage.component}</span>
                  <h3 className="mt-[0.2rem] text-[1.35rem] font-extrabold text-ink">
                    Stage {currentStage.id}: {currentStage.title}
                  </h3>
                  <p className="text-sm text-ink-muted">{currentStage.subtitle}</p>
                </div>
              </div>

              <div className="flex gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  size="md"
                  className="h-auto rounded-lg border-border bg-surface px-6 py-3 font-bold text-ink hover:border-accent hover:bg-surface-elevated hover:text-accent"
                  onClick={handlePrev}
                  disabled={activeStageId === 1}
                  aria-label="Previous Stage"
                  data-testid="prev-stage-btn"
                >
                  ← Previous
                </Button>
                <Button
                  type="button"
                  variant="primary"
                  size="md"
                  className="h-auto rounded-lg bg-accent px-6 py-3 font-bold text-canvas shadow-[0_4px_14px_rgba(0,0,0,0.15)] hover:opacity-[0.92]"
                  onClick={handleNext}
                  disabled={activeStageId === FACTORY_STAGES.length}
                  aria-label="Next Stage"
                  data-testid="next-stage-btn"
                >
                  Next →
                </Button>
              </div>
            </div>

            <div className="grid grid-cols-[repeat(auto-fit,minmax(min(260px,100%),1fr))] gap-6 border-t border-border pt-6">
              <div className="flex min-w-0 flex-col gap-3" data-testid="stage-what-happens">
                <h4 className="text-[0.8125rem] font-bold uppercase tracking-[0.05em] text-ink-muted">
                  What Happens
                </h4>
                <ul className="flex list-none flex-col gap-2 text-sm leading-[1.45] text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                  {currentStage.whatHappens.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
              </div>

              <div
                className="flex min-w-0 flex-col gap-3 rounded-lg border border-border bg-surface-elevated p-4"
                data-testid="stage-guardrails"
              >
                <h4 className="text-[0.8125rem] font-bold uppercase tracking-[0.05em] text-ink-muted">
                  Guardrails
                </h4>
                <ul className="flex list-none flex-col gap-2 text-sm leading-[1.45] text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                  {currentStage.guardrails.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
              </div>
            </div>
          </Card>
        </Tabs.Panel>
      </Tabs.Root>
    </div>
  );
}
