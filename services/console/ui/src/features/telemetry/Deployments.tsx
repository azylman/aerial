import { Badge, type BadgeTone, Card, type CardProps, cn, Icon, Link, Progress, StatusDot, Text, type TextTone, Tooltip } from '@aerial/ui';

type CardTone = NonNullable<CardProps['tone']>;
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

const DEPLOY_CARD_TONE: Readonly<Record<string, NonNullable<CardProps['tone']>>> = {
  'stage-live': 'ok',
  'stage-swapping': 'info',
  'stage-awaiting_pull': 'accent',
  'stage-pulling': 'accent',
  'stage-active': 'accent',
  'stage-building': 'accent',
  'stage-failed': 'danger',
  'stage-degraded': 'danger',
};

const COMPACT_CARD_TONE: Readonly<Record<string, NonNullable<CardProps['tone']>>> = {
  'stage-live': 'ok',
  'stage-swapping': 'info',
  'stage-pulling': 'accent',
  'stage-awaiting_pull': 'accent',
  'stage-failed': 'danger',
  'stage-degraded': 'danger',
};

const BADGE_TONE: Readonly<Record<string, BadgeTone>> = {
  neutral: 'neutral',
  live: 'ok',
  swapping: 'info',
  pulling: 'accent',
  failed: 'danger',
  active: 'accent',
};

const badgeTone = (key: string): BadgeTone => BADGE_TONE[key] ?? 'neutral';

const STEP_PANEL_TONE: Readonly<Record<string, CardTone>> = {
  'step-completed': 'ok',
  'step-active': 'accent',
  'step-failed': 'danger',
  'step-pending': 'default',
};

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

const CHIP_TONE: Readonly<Record<string, CardTone>> = {
  'chip-done': 'ok',
  'chip-running': 'warn',
  'chip-queued': 'default',
  'chip-failed': 'danger',
};

const CHIP_TEXT_CLASS: Readonly<Record<string, string>> = {
  'chip-done': 'text-ok',
  'chip-running': 'text-warn',
  'chip-queued': 'text-ink-muted',
  'chip-failed': 'text-danger',
};

function MatrixChip({ chip }: { readonly chip: ChipModel }) {
  const open = (): void => openServiceDrawer(chip.name);
  const styleKey = suffixToken(chip.className);
  const tone = CHIP_TONE[styleKey] ?? 'default';
  return (
    <Tooltip.Root>
      <Tooltip.Trigger
        render={
          <Card
            variant="recessed"
            padding="none"
            tone={tone}
            interactive
            render={
              <button
                type="button"
                onClick={(e: MouseEvent) => {
                  e.stopPropagation();
                  open();
                }}
              />
            }
            className={cn(
              chip.className,
              'relative inline-flex flex-row items-center overflow-visible touch-manipulation select-none after:absolute after:-inset-x-1 after:-inset-y-2.5 after:content-[\'\']',
            )}
          >
            <span
              className={cn(
                'inline-flex min-h-6 items-center gap-1 px-2 py-1 text-xs font-bold uppercase tracking-wide',
                CHIP_TEXT_CLASS[styleKey] ?? 'text-ink-muted',
              )}
            >
              {chip.label} <Glyph name={chip.icon} />
            </span>
          </Card>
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
  const tone = STEP_PANEL_TONE[statusKey] ?? 'default';
  return (
    <Card
      variant="recessed"
      tone={tone}
      className={cn(step.className, 'gap-1.5')}
    >
      <div className={cn('flex flex-col gap-1.5', statusKey === 'step-pending' && 'opacity-45')}>
        <div className="step-header flex items-center justify-between">
          <span className="step-icon text-lg">{step.icon}</span>
          {statusKey === 'step-failed' ? (
            <Badge tone="danger" size="sm" className="step-status-badge">
              <Glyph name={step.statusIcon} /> {step.statusText}
            </Badge>
          ) : (
            <Text
              as="span"
              size="xs"
              weight="bold"
              tone={STEP_STATUS_TONE[statusKey] ?? 'muted'}
              className="step-status-badge"
            >
              <Glyph name={step.statusIcon} /> {step.statusText}
            </Text>
          )}
        </div>
        <Text as="div" size="xs" weight="bold" className="step-name">{step.name}</Text>
        {step.chips.length === 0 ? null : (
          <div className="matrix-chips-container mt-1.5 flex flex-wrap gap-1">
            {step.chips.map((chip) => (
              <MatrixChip key={chip.name} chip={chip} />
            ))}
          </div>
        )}
      </div>
    </Card>
  );
}

/** Full pipeline card; memoized on the reconciled deployment object. */
export const DeployCard = memo(function DeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = deployCardModel(dep);
  const stageKey = suffixToken(m.className);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <Card
      tone={DEPLOY_CARD_TONE[stageKey] ?? 'default'}
      interactive
      className={cn(m.className, 'gap-0')}
    >
      <div className="deploy-card-header flex flex-wrap items-center justify-between gap-2">
        <div className="deploy-target flex min-w-0 flex-wrap items-center gap-2.5">
          {m.repo === null ? null : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <Badge tone="info" size="sm" className="deploy-repo-badge max-w-[180px] max-md:max-w-[130px]">
                    <Glyph name="package" /> <span className="truncate">{m.repo}</span>
                  </Badge>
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
            <Badge tone="accent" size="sm" className="deploy-commit">
              {m.commit}
            </Badge>
          ) : (
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <Link href={m.commitUrl} external className="deploy-commit-link">
                    <Text as="span" size="sm" weight="bold" mono className="inline-flex items-center gap-1">
                      {m.commit} <Icon name="arrow-up-right" size={12} />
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
                  <Badge tone="neutral" size="sm" className="deploy-commit-time">
                    <Glyph name="clock" /> {m.commitTime.text}
                  </Badge>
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
                  <Link href={m.runUrl} external className="deploy-run-link">
                    <Text as="span" size="xs" weight="bold" mono className="inline-flex items-center gap-1">
                      RUN LOGS <Icon name="arrow-up-right" size={12} />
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
        <div className="flex items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <Badge tone={badgeTone(badgeKey)} size="sm" className={m.badgeClass}>
            <Glyph name="bolt" /> {m.stageText}
          </Badge>
        </div>
      </div>
      <div className="deploy-steps-grid my-5 grid grid-cols-[repeat(auto-fit,minmax(130px,1fr))] gap-3 max-md:grid-cols-1">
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
        className="mb-2.5 gap-0"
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
      <Text as="div" size="xs" tone="muted" tabular className="deploy-footer flex justify-between">
        <span>{m.footer}</span>
        <span>STARTED: {m.started}</span>
      </Text>
    </Card>
  );
});

export const CompactDeployCard = memo(function CompactDeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = compactDeployModel(dep);
  const stageKey = suffixToken(m.className);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <Card
      padding="none"
      interactive
      tone={COMPACT_CARD_TONE[stageKey] ?? 'default'}
      className={cn(m.className, 'mb-2')}
    >
      <div className="flex w-full items-center justify-between gap-3 px-3.5 py-2">
        <Text as="span" size="sm" tone="accent" weight="bold" mono className="compact-commit">
          {m.commit}
        </Text>
        <Text as="span" size="sm" tone="muted" truncate className="compact-title min-w-0 flex-1">{m.title}</Text>
        <Badge tone={badgeTone(badgeKey)} size="sm" className={m.badgeClass}>
          <GlyphText icon={m.badgeIcon} text={m.badgeText} />
        </Badge>
        <span className="compact-toggle inline-flex text-ink-muted">
          <Icon name="chevron-down" size={14} />
        </span>
      </div>
    </Card>
  );
});

/** The deployment pipeline card list. */
export const Deployments = memo(function Deployments() {
  const deploys = useConsoleStore(selectDeploys);
  const loaded = useConsoleStore((s) => s.status.cluster.data !== null);
  if (!loaded) return <div className="deployments-container flex flex-col gap-4" />;
  return (
    <div className="deployments-container flex flex-col gap-4">
      {deploys.length === 0 ? (
        <div className="deploy-idle-card flex min-w-0 flex-row items-center justify-between gap-3.5 rounded-xl border border-dashed border-border px-4 py-3.5 text-left text-sm">
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <span aria-hidden="true" className="inline-flex shrink-0 items-center text-ink-muted">
              <StatusDot tone="ok" />
            </span>
            <Text as="div" size="sm" tone="ok" className="min-w-0 flex-1">
              ALL SERVICES IN SYNC // NO PENDING DEPLOYS
            </Text>
          </div>
          <Text as="div" size="sm" tone="muted" className="shrink-0">FLUX RECONCILING</Text>
        </div>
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
    <Badge tone={badgeTone(badge.className)} size="sm" id="deploy-count-badge">
      <GlyphText icon={badge.icon} text={badge.text} />
    </Badge>
  );
});
