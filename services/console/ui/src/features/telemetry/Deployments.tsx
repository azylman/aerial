import { Accordion, Badge, type BadgeTone, Button, Card, cn, Icon, Link, Progress, StatusDot, type StatusDotTone, Text, type TextTone, Tooltip } from '@aerial/ui';
import { type MouseEvent, memo } from 'react';
import type { DeploymentStatus } from '../../api/types';
import { TimerBadge } from '../../components/ElapsedTicker';
import { Glyph, GlyphText } from '../../components/Glyph';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import {
  type ChipModel,
  compactDeployModel,
  deployBadge,
  deployCardModel,
  deploySteps,
  isCompactDeploy,
  type StepModel,
} from './model';
import { openServiceDrawer } from './openService';

const EMPTY_DEPLOYS: readonly DeploymentStatus[] = Object.freeze([]);
const selectDeploys = (s: ConsoleState): readonly DeploymentStatus[] => s.status.cluster.data?.deployments ?? EMPTY_DEPLOYS;

const BADGE_TONE: Readonly<Record<string, BadgeTone>> = {
  neutral: 'neutral',
  live: 'ok',
  swapping: 'info',
  pulling: 'accent',
  failed: 'danger',
  active: 'accent',
};

const badgeTone = (key: string): BadgeTone => BADGE_TONE[key] ?? 'neutral';

const STEP_STATUS_TONE: Readonly<Record<string, TextTone>> = {
  'step-completed': 'ok',
  'step-active': 'accent',
  'step-failed': 'danger',
  'step-pending': 'muted',
};

function suffixToken(className: string): string {
  const idx = className.lastIndexOf(' ');
  return idx === -1 ? className : className.slice(idx + 1);
}

const CHIP_TEXT_TONE: Readonly<Record<string, TextTone>> = {
  'chip-done': 'ok',
  'chip-running': 'warn',
  'chip-queued': 'muted',
  'chip-failed': 'danger',
};

const CHIP_DOT_TONE: Readonly<Record<string, StatusDotTone>> = {
  'chip-done': 'ok',
  'chip-running': 'warn',
  'chip-queued': 'neutral',
  'chip-failed': 'danger',
};

function MatrixChip({ chip }: { readonly chip: ChipModel }) {
  const open = (): void => openServiceDrawer(chip.name);
  const styleKey = suffixToken(chip.className);
  return (
    <Tooltip.Root>
      <Tooltip.Trigger
        render={
          <Button
            variant="secondary"
            size="sm"
            touchTarget
            onClick={(e: MouseEvent) => {
              e.stopPropagation();
              open();
            }}
            className={cn(chip.className, 'max-w-full min-w-0 gap-1.5')}
          >
            <StatusDot tone={CHIP_DOT_TONE[styleKey] ?? 'neutral'} />
            <Text
              as="span"
              size="xs"
              weight="bold"
              tone={CHIP_TEXT_TONE[styleKey] ?? 'muted'}
              className="inline-flex min-w-0 items-center gap-1"
            >
              <span className="min-w-0 truncate">{chip.label}</span>
              <span className="inline-flex shrink-0 items-center">
                <Glyph name={chip.icon} />
              </span>
            </Text>
          </Button>
        }
      />
      <Tooltip.Portal>
        <Tooltip.Positioner>
          <Tooltip.Popup>{chip.title}</Tooltip.Popup>
        </Tooltip.Positioner>
      </Tooltip.Portal>
    </Tooltip.Root>
  );
}

function StepPanel({ step }: { readonly step: StepModel }) {
  const statusKey = suffixToken(step.className);
  return (
    <div className={cn(step.className, 'flex min-w-0 flex-col gap-1.5 bg-canvas px-3.5 py-3 @md:last:odd:col-span-2 @4xl:last:odd:col-span-1')}>
      <div className="step-header flex items-center justify-between gap-2">
        <Text as="span" size="lg" aria-hidden="true" className="step-icon shrink-0">{step.icon}</Text>
        {statusKey === 'step-failed' ? (
          <Badge tone="danger" className="step-status-badge">
            <Glyph name={step.statusIcon} /> {step.statusText}
          </Badge>
        ) : (
          <Text
            as="span"
            size="xs"
            weight="bold"
            tone={STEP_STATUS_TONE[statusKey] ?? 'muted'}
            className="step-status-badge inline-flex items-center gap-1 whitespace-nowrap"
          >
            <Glyph name={step.statusIcon} /> {step.statusText}
          </Text>
        )}
      </div>
      <Text
        as="div"
        size="xs"
        weight="bold"
        tone={statusKey === 'step-pending' ? 'muted' : 'default'}
        className="step-name min-w-0 break-words"
      >
        {step.name}
      </Text>
      {step.chips.length === 0 ? null : (
        <div className="matrix-chips-container mt-1 flex flex-wrap gap-1.5">
          {step.chips.map((chip) => (
            <MatrixChip key={chip.name} chip={chip} />
          ))}
        </div>
      )}
    </div>
  );
}

/** Full pipeline section; memoized on the reconciled deployment object. */
export const DeployCard = memo(function DeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = deployCardModel(dep);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <div
      className={cn(m.className, '@container flex flex-col gap-3.5 border-t border-border pt-3.5 first:border-t-0 first:pt-0')}
    >
      <div className="deploy-card-header flex flex-wrap items-center justify-between gap-2">
        <div className="deploy-target flex min-w-0 flex-wrap items-center gap-2.5">
          {m.repo === null ? null : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <span
                    tabIndex={0}
                    className="inline-flex max-w-44 rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface max-md:max-w-32"
                  >
                    <Badge tone="info" className="deploy-repo-badge max-w-full">
                      <Glyph name="package" /> <span className="min-w-0 truncate">{m.repo}</span>
                    </Badge>
                  </span>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner>
                  <Tooltip.Popup>{`Repository: ${m.repo}`}</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          )}
          {m.commitUrl === null ? (
            <Badge tone="accent" className="deploy-commit">
              {m.commit}
            </Badge>
          ) : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <Link href={m.commitUrl} external className="deploy-commit-link inline-flex items-center">
                    <Text as="span" size="sm" weight="bold" mono>
                      <span className="inline-flex items-center gap-1 max-md:min-h-11">
                        {m.commit} <Icon name="arrow-up-right" size={12} />
                      </span>
                    </Text>
                  </Link>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner>
                  <Tooltip.Popup>View commit on GitHub</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          )}
          {m.commitTime === null ? null : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <span
                    tabIndex={0}
                    className="inline-flex rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
                  >
                    <Badge tone="neutral" className="deploy-commit-time">
                      <Glyph name="clock" /> {m.commitTime.text}
                    </Badge>
                  </span>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner>
                  <Tooltip.Popup>{`Committed: ${m.commitTime.iso}`}</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          )}
          {m.runUrl === null ? null : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <Link href={m.runUrl} external className="deploy-run-link inline-flex items-center whitespace-nowrap">
                    <Text as="span" size="xs" weight="semibold">
                      <span className="inline-flex items-center gap-1 whitespace-nowrap max-md:min-h-11">
                        Run logs <Icon name="arrow-up-right" size={12} />
                      </span>
                    </Text>
                  </Link>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner>
                  <Tooltip.Popup>Open GitHub Actions Run</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <Badge tone={badgeTone(badgeKey)} className={m.badgeClass}>
            <Glyph name="bolt" /> {m.stageText}
          </Badge>
        </div>
      </div>
      <div className="deploy-steps-grid grid grid-cols-1 gap-px overflow-hidden rounded-md border border-border bg-border @md:grid-cols-2 @4xl:auto-cols-fr @4xl:grid-flow-col">
        {deploySteps(dep).map((step) => (
          <StepPanel key={step.key} step={step} />
        ))}
      </div>
      <Progress.Root
        value={m.progress}
        size="md"
        tone="accent"
        active={m.inFlight}
        aria-label={`Deployment progress for ${m.repo ?? m.commit}`}
        className="gap-0"
      >
        <Progress.Track
          size="md"
          className="deploy-progress-bg"
        >
          <Progress.Indicator
            tone="accent"
            className="deploy-progress-fill"
          />
        </Progress.Track>
      </Progress.Root>
      <Text as="div" size="xs" tone="muted" tabular className="deploy-footer flex min-w-0 flex-wrap justify-between gap-x-3 gap-y-1">
        <span className="min-w-0 break-words">{m.footer}</span>
        <span className="shrink-0">STARTED: {m.started}</span>
      </Text>
    </div>
  );
});

export const CompactDeployCard = memo(function CompactDeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = compactDeployModel(dep);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <Accordion.Root className={m.className}>
      <Accordion.Item value={dep.id}>
        <Accordion.Header>
          <Accordion.Trigger className="compact-toggle">
            <div className="flex w-full min-w-0 items-center justify-between gap-3">
              <Text as="span" size="sm" tone="accent" weight="bold" mono className="compact-commit shrink-0">
                {m.commit}
              </Text>
              <Text as="span" size="sm" tone="muted" truncate className="compact-title min-w-0 flex-1">{m.title}</Text>
              <Badge tone={badgeTone(badgeKey)} className={cn(m.badgeClass, 'shrink-0')}>
                <GlyphText icon={m.badgeIcon} text={m.badgeText} />
              </Badge>
            </div>
          </Accordion.Trigger>
        </Accordion.Header>
        <Accordion.Panel overflow="visible">
          <DeployCard dep={dep} />
        </Accordion.Panel>
      </Accordion.Item>
    </Accordion.Root>
  );
});

/** The deployment pipeline card list. */
export const Deployments = memo(function Deployments() {
  const deploys = useConsoleStore(selectDeploys);
  const loaded = useConsoleStore((s) => s.status.cluster.data !== null);
  if (!loaded) {
    return (
      <div className="deployments-container flex min-w-0 flex-col gap-4" role="status" aria-busy="true">
        <span className="sr-only">Loading deployments…</span>
      </div>
    );
  }
  return (
    <div className="deployments-container flex min-w-0 flex-col gap-4">
      {deploys.length === 0 ? (
        <Card variant="recessed" className="deploy-idle-card flex-row flex-wrap items-center justify-between gap-3.5 text-left">
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <span aria-hidden="true" className="inline-flex shrink-0 items-center">
              <StatusDot tone="ok" />
            </span>
            <Text as="div" size="sm" tone="ok" className="min-w-0 flex-1 break-words">
              ALL SERVICES IN SYNC // NO PENDING DEPLOYS
            </Text>
          </div>
          <Text as="div" size="sm" tone="muted" className="shrink-0">FLUX RECONCILING</Text>
        </Card>
      ) : (
        deploys.map((dep, i) =>
          isCompactDeploy(dep.stage, i, deploys.length) ? (
            <CompactDeployCard key={dep.id} dep={dep} />
          ) : (
            <DeployCard key={dep.id} dep={dep} />
          ),
        )
      )}
    </div>
  );
});

/** DEPLOYMENT PIPELINE header badge; static `IN SYNC` until the first status poll lands. */
export const DeployBadge = memo(function DeployBadge() {
  const deploys = useConsoleStore((s) => s.status.cluster.data?.deployments ?? null);
  const badge = deploys === null ? { icon: null, text: 'IN SYNC', className: 'neutral' } : deployBadge(deploys);
  return (
    <Badge tone={badgeTone(badge.className)} id="deploy-count-badge">
      <GlyphText icon={badge.icon} text={badge.text} />
    </Badge>
  );
});
