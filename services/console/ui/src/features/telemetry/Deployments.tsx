import { Card, type CardProps, cn, EmptyState, Progress, StatusDot } from '@aerial/ui';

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
  SECTION_BADGE_CLASS,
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

const COMPACT_BADGE_CLASS: Readonly<Record<string, string>> = {
  live: 'border border-ok-border bg-ok-soft text-ok',
  swapping: 'border border-info-border bg-info-soft text-info',
  pulling: 'border border-accent-border bg-accent-soft text-accent',
  failed: 'border border-danger-border bg-danger-soft text-danger',
  active: 'border border-accent-border bg-accent-soft text-accent',
};

const STAGE_BADGE_CLASS: Readonly<Record<string, string>> = {
  live: 'border-ok bg-ok-soft text-ok',
  swapping: 'border-info bg-info-soft text-info',
  pulling: 'border-accent bg-accent-soft text-accent',
  failed: 'border-danger bg-danger-soft text-danger',
  active: 'border-accent bg-accent-soft text-accent',
};

const STEP_PANEL_TONE: Readonly<Record<string, CardTone>> = {
  'step-completed': 'ok',
  'step-active': 'accent',
  'step-failed': 'danger',
  'step-pending': 'default',
};

const STEP_STATUS_CLASS: Readonly<Record<string, string>> = {
  'step-completed': 'text-ok',
  'step-active': 'text-accent',
  'step-failed': 'rounded border border-danger bg-danger-soft px-1 text-danger',
  'step-pending': 'text-ink-muted',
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
    <Card
      variant="inset"
      padding="none"
      tone={tone}
      surface={tone === 'default' ? 'default' : 'soft'}
      interactive
      render={
        <button
          type="button"
          title={chip.title}
          onClick={(e: MouseEvent) => {
            e.stopPropagation();
            open();
          }}
        />
      }
      className={cn(
        chip.className,
        'relative inline-flex flex-row items-center overflow-visible touch-manipulation select-none after:absolute after:-inset-x-1 after:-inset-y-[10px] after:content-[\'\']',
        styleKey === 'chip-running' && 'motion-ready:animate-[pulse-border_1.2s_infinite_alternate]',
      )}
    >
      <span
        className={cn(
          'inline-flex min-h-[24px] items-center gap-1 px-2 py-[3px] text-xs font-bold uppercase tracking-wide',
          CHIP_TEXT_CLASS[styleKey] ?? 'text-ink-muted',
        )}
      >
        {chip.label} <Glyph name={chip.icon} />
      </span>
    </Card>
  );
}

function StepPanel({ step }: { readonly step: StepModel }) {
  const statusKey = suffixToken(step.className);
  const tone = STEP_PANEL_TONE[statusKey] ?? 'default';
  return (
    <Card
      variant="inset"
      padding="sm"
      tone={tone}
      surface={tone === 'default' ? 'default' : 'soft'}
      className={cn(
        step.className,
        statusKey === 'step-active' && 'motion-ready:animate-[pulse-panel_1.5s_infinite_alternate]',
        'gap-[0.4rem]',
      )}
    >
      <div className={cn('flex flex-col gap-[0.4rem]', statusKey === 'step-pending' && 'opacity-45')}>
        <div className="step-header flex items-center justify-between">
          <span className="step-icon text-lg">{step.icon}</span>
          <span
            className={cn(
              'step-status-badge text-xs font-extrabold tracking-wide',
              STEP_STATUS_CLASS[statusKey],
            )}
          >
            <Glyph name={step.statusIcon} /> {step.statusText}
          </span>
        </div>
        <div className="step-name text-xs font-bold leading-tight text-ink">{step.name}</div>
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
      padding="md"
      interactive
      className={cn(
        m.className,
        'gap-0 transition-[border-color,box-shadow] duration-[250ms] ease-out motion-reduce:transition-none',
      )}
    >
      <div className="deploy-card-header flex flex-wrap items-center justify-between gap-2">
        <div className="deploy-target flex min-w-0 flex-wrap items-center gap-[0.6rem]">
          {m.repo === null ? null : (
            <span
              className="deploy-repo-badge inline-flex max-w-[180px] items-center gap-1 overflow-hidden text-ellipsis whitespace-nowrap rounded-sm border border-info-border bg-info-soft px-2 py-0.5 font-mono text-xs font-bold text-info max-md:max-w-[130px]"
              title={`Repository: ${m.repo}`}
            >
              <Glyph name="package" /> {m.repo}
            </span>
          )}
          {m.commitUrl === null ? (
            <span className="deploy-commit rounded-sm border border-accent-border bg-accent-soft px-2 py-0.5 text-sm text-accent">
              {m.commit}
            </span>
          ) : (
            <a
              href={m.commitUrl}
              target="_blank"
              rel="noopener"
              className="deploy-commit-link inline-flex items-center gap-1 rounded-sm border border-accent-border bg-accent-soft px-2 py-0.5 text-sm font-bold text-accent no-underline transition-[background-color,border-color,color] duration-200 ease-out hover:border-accent hover:bg-accent-soft hover:text-ink motion-reduce:transition-none"
              title="View commit on GitHub"
            >
              {m.commit} ↗
            </a>
          )}
          {m.commitTime === null ? null : (
            <span
              className="deploy-commit-time inline-flex items-center gap-1 whitespace-nowrap rounded-sm border border-border bg-surface-elevated px-[7px] py-0.5 font-mono text-xs text-ink-muted"
              title={`Committed: ${m.commitTime.iso}`}
            >
              <Glyph name="clock" /> {m.commitTime.text}
            </span>
          )}
          {m.runUrl === null ? null : (
            <a
              href={m.runUrl}
              target="_blank"
              rel="noopener"
              className="deploy-run-link inline-flex items-center gap-1 rounded-sm border border-warn-border bg-warn-soft px-2 py-0.5 text-xs font-bold text-warn no-underline transition-[background-color,border-color,color] duration-200 ease-out hover:border-warn hover:bg-warn-soft hover:text-ink motion-reduce:transition-none"
              title="Open GitHub Actions Run"
            >
              RUN LOGS ↗
            </a>
          )}
        </div>
        <div className="flex items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <span
            className={`${m.badgeClass} ${cn(
              'rounded-sm border px-[0.8rem] py-[0.3rem] text-xs font-extrabold tracking-wide',
              badgeKey !== 'live' && badgeKey !== 'failed' && 'motion-ready:animate-[pulse-border_1.5s_infinite_alternate]',
              STAGE_BADGE_CLASS[badgeKey],
            )}`}
          >
            <Glyph name="bolt" /> {m.stageText}
          </span>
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
        className="mb-[0.6rem] gap-0"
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
      <div className="deploy-footer flex justify-between text-xs text-ink-muted tabular-nums">
        <span>{m.footer}</span>
        <span>STARTED: {m.started}</span>
      </div>
    </Card>
  );
});

export const CompactDeployCard = memo(function CompactDeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = compactDeployModel(dep);
  const stageKey = suffixToken(m.className);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <Card
      size="md"
      padding="none"
      interactive
      tone={COMPACT_CARD_TONE[stageKey] ?? 'default'}
      className={cn(
        m.className,
        'mb-2 cursor-pointer transition-[border-color,box-shadow,transform] duration-200 ease-out hover:-translate-y-px motion-reduce:transition-none motion-reduce:hover:translate-y-0',
      )}
    >
      <div className="flex w-full items-center justify-between gap-3 px-3.5 py-2">
        <span className="compact-commit font-mono font-bold text-accent">
          {m.commit}
        </span>
        <span className="compact-title min-w-0 flex-1 truncate text-ink-muted">{m.title}</span>
        <span
          className={`${m.badgeClass} ${cn(
            'rounded-sm px-2 py-0.5 text-xs font-bold uppercase tracking-wide',
            COMPACT_BADGE_CLASS[badgeKey],
          )}`}
        >
          <GlyphText icon={m.badgeIcon} text={m.badgeText} />
        </span>
        <span className="compact-toggle text-sm text-ink-muted">▾</span>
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
        <EmptyState
          variant="dashed"
          layout="horizontal"
          size="md"
          icon={<StatusDot tone="ok" size="sm" />}
          title={<span className="font-normal text-ok">ALL SERVICES IN SYNC // NO PENDING DEPLOYS</span>}
          action={<div className="text-ink-muted">FLUX RECONCILING</div>}
          className="deploy-idle-card"
        />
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
  const badge = deploys === null ? { icon: null, text: 'IN SYNC', className: SECTION_BADGE_CLASS.neutral } : deployBadge(deploys);
  return (
    <span className={badge.className} id="deploy-count-badge">
      <GlyphText icon={badge.icon} text={badge.text} />
    </span>
  );
});
