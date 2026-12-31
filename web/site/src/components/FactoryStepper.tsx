import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Badge, Button, Card, Heading, Icon, IconBadge, Text, cn } from '@aerial/ui';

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
  1: <Icon name="checklist" size={20} />,
  2: <Icon name="git-branch" size={20} />,
  3: <Icon name="bolt" size={20} />,
  4: <Icon name="shield" size={20} />,
  5: <Icon name="sync" size={20} />,
};

const LOOP_ICON: ReactNode = <Icon name="sync" size={16} />;

export function FactoryStepper() {
  const [activeStageId, setActiveStageId] = useState<number>(1);
  const [remediationMode, setRemediationMode] = useState<boolean>(false);
  const stepperScrollRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const container = stepperScrollRef.current!;
    const activeStep = container.querySelector<HTMLElement>(`[data-step-id="${activeStageId}"]`)!;
    const containerRect = container.getBoundingClientRect();
    const stepRect = activeStep.getBoundingClientRect();
    // Derive container-relative offsets from bounding rects so page gutters and
    // intermediate non-positioned wrappers cannot skew horizontal scrollLeft.
    const stepLeft = stepRect.left - containerRect.left + container.scrollLeft;
    const stepRight = stepLeft + stepRect.width;
    const viewLeft = container.scrollLeft;
    const viewRight = viewLeft + container.clientWidth;
    if (stepLeft < viewLeft) {
      container.scrollLeft = stepLeft;
    } else if (stepRight > viewRight) {
      container.scrollLeft = stepRight - container.clientWidth;
    }
  }, [activeStageId]);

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
        <Text as="div" size="sm" tone="accent" weight="bold" uppercase className="mb-2">
          Software Factory · Continuous CI/CD Pipeline
        </Text>
        <h2 className="mb-3 text-2xl sm:text-4xl font-extrabold leading-tight text-ink">
          Autonomous Software Factory
        </h2>
        <Text size="base" tone="muted" className="mb-8 max-w-[760px]">
          Every change Aerial authors—from a new homelab service or sidecar to a config update—moves through the same
          five-stage CI/CD pipeline from shared task list to live Flux rollout on your cluster, with automatic branch repair when CI or review fails.
        </Text>

        <div className="mt-2 flex flex-wrap gap-4">
          <Button
            type="button"
            variant={remediationMode ? 'primary' : 'secondary'}
            size="md"
            onClick={() => setRemediationMode(!remediationMode)}
            data-testid="toggle-remediation"
            aria-pressed={remediationMode}
          >
            {LOOP_ICON}
            <span>{remediationMode ? 'Hide Self-Healing Loop' : 'Show Self-Healing Loop'}</span>
          </Button>
          <Button
            nativeButton={false}
            role="link"
            variant="secondary"
            size="md"
            render={<a href="#skill-refinement" data-testid="factory-skills-link" />}
          >
            <span>Explore 8 Engineering Skills</span>
            <Icon name="arrow-down" size={15} />
          </Button>
        </div>
      </div>

      {/* Remediation Flow Callout Banner */}
      {remediationMode ? (
        <Card
          tone="accent"
          className="flex-row gap-4"
          data-testid="remediation-banner"
        >
          <IconBadge tone="accent" size="md" aria-hidden="true">
            {STAGE_ICONS[5]}
          </IconBadge>
          <div className="min-w-0 flex-1">
            <Heading level={3} size="md" className="mb-1.5">Autonomous Self-Healing Loop</Heading>
            <Text size="sm">
              When CI or the code review panel flags an issue, a webhook wakes a worker with the failure logs to patch
              the branch, re-run checks, and roll out via Flux automatically.
            </Text>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Badge tone="danger" size="sm">
                CI / Review Fails
              </Badge>
              <span className="inline-flex text-ink-muted">
                <Icon name="arrow-right" size={14} />
              </span>
              <Badge tone="info" size="sm">
                Webhook Wake
              </Badge>
              <span className="inline-flex text-ink-muted">
                <Icon name="arrow-right" size={14} />
              </span>
              <Badge tone="warn" size="sm">
                Isolated Fix
              </Badge>
              <span className="inline-flex text-ink-muted">
                <Icon name="arrow-right" size={14} />
              </span>
              <Badge tone="accent" size="sm">
                Auto Re-Verify
              </Badge>
              <span className="inline-flex text-ink-muted">
                <Icon name="arrow-right" size={14} />
              </span>
              <Badge tone="ok" size="sm">
                Flux Rollout
              </Badge>
            </div>
          </div>
        </Card>
      ) : null}

      {/* Stepper Progress Bar & Details */}
      <div
        ref={stepperScrollRef}
        className="w-full overflow-x-auto pb-1"
        data-testid="factory-stepper-scroll"
      >
        <nav aria-label="Software Factory Stages" className="min-w-[640px]">
          <ol className="m-0 flex w-full list-none items-stretch gap-2 p-0">
            {FACTORY_STAGES.map((stage) => {
              const isActive = stage.id === activeStageId;
              const isDone = stage.id < activeStageId;
              const status = isActive ? 'active' : isDone ? 'done' : 'pending';
              return (
                <li
                  key={stage.id}
                  data-step-id={stage.id}
                  data-status={status}
                  className="flex min-w-0 flex-1"
                >
                  <Card
                    interactive
                    selected={isActive}
                    tone={isDone ? 'ok' : isActive ? 'accent' : 'default'}
                    className="w-full gap-1.5 text-left"
                    render={
                      <button
                        type="button"
                        aria-current={isActive ? 'step' : undefined}
                        onClick={() => setActiveStageId(stage.id)}
                      />
                    }
                  >
                    <div className="flex w-full items-center gap-2">
                      <span
                        aria-hidden="true"
                        className={cn(
                          'inline-flex size-6 shrink-0 items-center justify-center rounded-full border font-mono text-xs font-semibold tabular-nums',
                          isDone
                            ? 'border-ok-border bg-ok-soft text-ok'
                            : isActive
                              ? 'border-transparent bg-accent-solid text-accent-fg'
                              : 'border-border bg-surface-elevated text-ink-muted',
                        )}
                      >
                        {isDone ? <Icon name="check" size={12} strokeWidth={2.25} /> : stage.id}
                      </span>
                      <Text as="span" size="xs" tone="muted" weight="medium">Stage {stage.id}</Text>
                      {isDone ? <span className="sr-only"> (completed)</span> : null}
                      {!isDone && !isActive ? <span className="sr-only"> (pending)</span> : null}
                    </div>
                    <Text as="span" size="xs" weight={isActive ? 'semibold' : 'medium'}>
                      {stage.title}
                    </Text>
                  </Card>
                </li>
              );
            })}
          </ol>
        </nav>
      </div>

      {/* Stage Inspection Details Card */}
      <Card
        className="gap-7"
        data-testid="stage-detail-content"
      >
        <div className="flex flex-wrap items-start justify-between gap-6">
          <div className="flex items-center gap-4">
            <IconBadge tone="accent" size="md" aria-hidden="true">
              {STAGE_ICONS[currentStage.id]}
            </IconBadge>
            <div>
              <Text as="span" size="xs" tone="accent" weight="bold" mono>{currentStage.component}</Text>
              <Heading level={3} size="xl" className="mt-1">
                Stage {currentStage.id}: {currentStage.title}
              </Heading>
              <Text size="sm" tone="muted">{currentStage.subtitle}</Text>
            </div>
          </div>

          <div className="flex gap-2">
            <Button
              type="button"
              variant="secondary"
              size="md"
              onClick={handlePrev}
              disabled={activeStageId === 1}
              aria-label="Previous Stage"
              data-testid="prev-stage-btn"
            >
              <Icon name="arrow-left" size={15} />
              <span>Previous</span>
            </Button>
            <Button
              type="button"
              variant="primary"
              size="md"
              onClick={handleNext}
              disabled={activeStageId === FACTORY_STAGES.length}
              aria-label="Next Stage"
              data-testid="next-stage-btn"
            >
              <span>Next</span>
              <Icon name="arrow-right" size={15} />
            </Button>
          </div>
        </div>

        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(260px,100%),1fr))] gap-6 border-t border-border pt-6">
          <div className="flex min-w-0 flex-col gap-3" data-testid="stage-what-happens">
            <h4>
              <Text as="span" size="sm" tone="muted" weight="bold" uppercase>
                What Happens
              </Text>
            </h4>
            <ul className="flex list-none flex-col gap-2 text-sm leading-normal text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
              {currentStage.whatHappens.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          </div>

          <Card
            variant="recessed"
            className="min-w-0"
            data-testid="stage-guardrails"
          >
            <h4>
              <Text as="span" size="sm" tone="muted" weight="bold" uppercase>
                Guardrails
              </Text>
            </h4>
            <ul className="flex list-none flex-col gap-2 text-sm leading-normal text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
              {currentStage.guardrails.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          </Card>
        </div>
      </Card>
    </div>
  );
}
