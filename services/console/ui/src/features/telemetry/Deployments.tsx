import { cn, EmptyState, Progress } from '@aerial/ui';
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
import { onActivateKey } from './ServicesGrid';

const EMPTY_DEPLOYS: readonly DeploymentStatus[] = Object.freeze([]);
const selectDeploys = (s: ConsoleState): readonly DeploymentStatus[] => s.status.cluster.data?.deployments ?? EMPTY_DEPLOYS;

const DEPLOY_CARD_STAGE_CLASS: Readonly<Record<string, string>> = {
  'stage-live': 'border-[rgb(var(--ae-ok-rgb)/0.4)] hover:border-[rgb(var(--ae-ok-rgb)/0.4)]',
  'stage-swapping': 'border-[rgb(var(--ae-info-rgb)/0.4)] hover:border-[rgb(var(--ae-info-rgb)/0.4)]',
  'stage-awaiting_pull': 'border-[rgb(var(--ae-accent-rgb)/0.4)] hover:border-[rgb(var(--ae-accent-rgb)/0.4)]',
  'stage-pulling': 'border-[rgb(var(--ae-accent-rgb)/0.4)] hover:border-[rgb(var(--ae-accent-rgb)/0.4)]',
  'stage-active': 'border-[rgb(var(--ae-accent-rgb)/0.4)] hover:border-[rgb(var(--ae-accent-rgb)/0.4)]',
  'stage-building': 'border-[rgb(var(--ae-accent-rgb)/0.4)] hover:border-[rgb(var(--ae-accent-rgb)/0.4)]',
  'stage-failed': 'border-[var(--accent-crimson)] hover:border-[var(--accent-crimson)]',
  'stage-degraded': 'border-[var(--accent-crimson)] hover:border-[var(--accent-crimson)]',
};

const COMPACT_STAGE_CLASS: Readonly<Record<string, string>> = {
  'stage-live': 'border-[rgb(var(--ae-ok-rgb)/0.3)] hover:border-[rgb(var(--ae-ok-rgb)/0.3)]',
  'stage-swapping': 'border-[rgb(var(--ae-info-rgb)/0.3)] hover:border-[rgb(var(--ae-info-rgb)/0.3)]',
  'stage-pulling': 'border-[rgb(var(--ae-accent-rgb)/0.3)] hover:border-[rgb(var(--ae-accent-rgb)/0.3)]',
  'stage-awaiting_pull': 'border-[rgb(var(--ae-accent-rgb)/0.3)] hover:border-[rgb(var(--ae-accent-rgb)/0.3)]',
  'stage-failed': 'border-[rgb(var(--ae-danger-rgb)/0.4)] hover:border-[rgb(var(--ae-danger-rgb)/0.4)]',
  'stage-degraded': 'border-[rgb(var(--ae-danger-rgb)/0.4)] hover:border-[rgb(var(--ae-danger-rgb)/0.4)]',
};

const COMPACT_BADGE_CLASS: Readonly<Record<string, string>> = {
  live: 'border border-[rgb(var(--ae-ok-rgb)/0.3)] bg-[rgb(var(--ae-ok-rgb)/0.12)] text-[var(--accent-emerald)]',
  swapping: 'border border-[rgb(var(--ae-info-rgb)/0.3)] bg-[rgb(var(--ae-info-rgb)/0.12)] text-[var(--accent-indigo)]',
  pulling: 'border border-[rgb(var(--ae-accent-rgb)/0.3)] bg-[rgb(var(--ae-accent-rgb)/0.12)] text-[var(--accent-primary)]',
  failed: 'border border-[rgb(var(--ae-danger-rgb)/0.4)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
  active: 'border border-[rgb(var(--ae-accent-rgb)/0.3)] bg-[rgb(var(--ae-accent-rgb)/0.12)] text-[var(--accent-primary)]',
};

const STAGE_BADGE_CLASS: Readonly<Record<string, string>> = {
  live: 'border-[var(--accent-emerald)] bg-[rgb(var(--ae-ok-rgb)/0.12)] text-[var(--accent-emerald)]',
  swapping: 'border-[var(--accent-indigo)] bg-[rgb(var(--ae-info-rgb)/0.12)] text-[var(--accent-indigo)]',
  pulling: 'border-[var(--accent-primary)] bg-[rgb(var(--ae-accent-rgb)/0.12)] text-[var(--accent-primary)]',
  failed: 'border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
  active: 'border-[var(--accent-primary)] bg-[rgb(var(--ae-accent-rgb)/0.12)] text-[var(--accent-primary)]',
};

const STEP_PANEL_CLASS: Readonly<Record<string, string>> = {
  'step-completed': 'border-[rgb(var(--ae-ok-rgb)/0.35)] bg-[rgb(var(--ae-ok-rgb)/0.08)] hover:border-[rgb(var(--ae-ok-rgb)/0.35)]',
  'step-active': 'border-[var(--accent-primary)] bg-[rgb(var(--ae-accent-rgb)/0.08)] shadow-[0_0_0_2px_rgb(var(--ae-accent-rgb)/0.12)] hover:border-[var(--accent-primary)]',
  'step-failed': 'border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.08)] hover:border-[var(--accent-crimson)]',
  'step-pending': 'border-dashed opacity-45',
};

const STEP_STATUS_CLASS: Readonly<Record<string, string>> = {
  'step-completed': 'text-[var(--accent-emerald)]',
  'step-active': 'text-[var(--accent-primary)]',
  'step-failed': 'rounded border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.12)] px-1 text-[var(--accent-crimson)]',
  'step-pending': 'text-ink-muted',
};

const CHIP_CLASS: Readonly<Record<string, string>> = {
  'chip-done': 'border border-[rgb(var(--ae-ok-rgb)/0.3)] bg-[rgb(var(--ae-ok-rgb)/0.12)] text-[var(--accent-emerald)]',
  'chip-running': 'border border-[var(--accent-amber)] bg-[rgb(var(--ae-warn-rgb)/0.12)] text-[var(--accent-amber)]',
  'chip-queued': 'border border-[var(--card-border)] bg-surface-elevated text-[var(--text-dim)]',
  'chip-failed': 'border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
};

function suffixToken(className: string): string {
  const idx = className.lastIndexOf(' ');
  return idx === -1 ? className : className.slice(idx + 1);
}

function MatrixChip({ chip }: { readonly chip: ChipModel }) {
  const open = (): void => openServiceDrawer(chip.name);
  const styleKey = suffixToken(chip.className);
  return (
    <span
      className={`${chip.className} ${cn(
        'relative inline-flex min-h-[24px] cursor-pointer touch-manipulation select-none items-center gap-1 rounded-[4px] px-2 py-[3px] text-[0.62rem] font-bold uppercase tracking-[0.5px] transition-[box-shadow,transform] duration-200 ease-out hover:-translate-y-px hover:shadow-[0_2px_6px_rgba(20,20,19,0.1)] after:absolute after:-inset-x-1 after:-inset-y-[10px] after:content-[\'\'] motion-reduce:transition-none motion-reduce:hover:translate-y-0',
        CHIP_CLASS[styleKey],
      )}`}
      role="button"
      tabIndex={0}
      title={chip.title}
      onClick={(e: MouseEvent) => {
        e.stopPropagation();
        open();
      }}
      onKeyDown={(e) => onActivateKey(e, open)}
    >
      {chip.label} <Glyph name={chip.icon} />
    </span>
  );
}

function StepPanel({ step }: { readonly step: StepModel }) {
  const statusKey = suffixToken(step.className);
  return (
    <div
      className={`${step.className} ${cn(
        'flex flex-col gap-[0.4rem] rounded-[8px] border border-[var(--card-border)] bg-surface-elevated p-3 transition-[background-color,border-color,box-shadow] duration-[250ms] ease-out hover:border-[var(--card-border-hover)] motion-reduce:transition-none',
        STEP_PANEL_CLASS[statusKey],
      )}`}
    >
      <div className="step-header flex items-center justify-between">
        <span className="step-icon text-[1.1rem]">{step.icon}</span>
        <span
          className={cn(
            'step-status-badge text-[0.65rem] font-extrabold tracking-[0.5px]',
            STEP_STATUS_CLASS[statusKey],
          )}
        >
          <Glyph name={step.statusIcon} /> {step.statusText}
        </span>
      </div>
      <div className="step-name text-[0.75rem] font-bold leading-[1.2] text-ink">{step.name}</div>
      {step.chips.length === 0 ? null : (
        <div className="matrix-chips-container mt-1.5 flex flex-wrap gap-1">
          {step.chips.map((chip) => (
            <MatrixChip key={chip.name} chip={chip} />
          ))}
        </div>
      )}
    </div>
  );
}

/** Full pipeline card; memoized on the reconciled deployment object. */
export const DeployCard = memo(function DeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = deployCardModel(dep);
  const stageKey = suffixToken(m.className);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <div
      className={`${m.className} ${cn(
        'relative overflow-hidden rounded-xl border border-[var(--card-border)] bg-[var(--card-bg)] px-6 py-5 shadow-[var(--accent-glow)] transition-[border-color,box-shadow] duration-[250ms] ease-out hover:border-[var(--card-border-hover)] hover:shadow-[0_4px_12px_rgba(20,20,19,0.08)] motion-reduce:transition-none',
        DEPLOY_CARD_STAGE_CLASS[stageKey],
      )}`}
    >
      <div className="deploy-card-header mb-[0.8rem] flex flex-wrap items-center justify-between gap-2">
        <div className="deploy-target flex min-w-0 flex-wrap items-center gap-[0.6rem]">
          {m.repo === null ? null : (
            <span
              className="deploy-repo-badge inline-flex max-w-[180px] items-center gap-1 overflow-hidden text-ellipsis whitespace-nowrap rounded-[4px] border border-[rgb(var(--ae-info-rgb)/0.25)] bg-[rgb(var(--ae-info-rgb)/0.1)] px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.78rem] font-bold text-[var(--accent-indigo)] max-md:max-w-[130px]"
              title={`Repository: ${m.repo}`}
            >
              <Glyph name="package" /> {m.repo}
            </span>
          )}
          {m.commitUrl === null ? (
            <span className="deploy-commit rounded-[4px] border border-[rgb(var(--ae-accent-rgb)/0.25)] bg-[rgb(var(--ae-accent-rgb)/0.1)] px-2 py-0.5 text-[0.8rem] text-[var(--accent-primary)]">
              {m.commit}
            </span>
          ) : (
            <a
              href={m.commitUrl}
              target="_blank"
              rel="noopener"
              className="deploy-commit-link inline-flex items-center gap-1 rounded-[4px] border border-[rgb(var(--ae-accent-rgb)/0.25)] bg-[rgb(var(--ae-accent-rgb)/0.1)] px-2 py-0.5 text-[0.8rem] font-bold text-[var(--accent-primary)] no-underline transition-[background-color,border-color,color] duration-200 ease-out hover:border-[var(--accent-primary)] hover:bg-[rgb(var(--ae-accent-rgb)/0.18)] hover:text-ink motion-reduce:transition-none"
              title="View commit on GitHub"
            >
              {m.commit} ↗
            </a>
          )}
          {m.commitTime === null ? null : (
            <span
              className="deploy-commit-time inline-flex items-center gap-1 whitespace-nowrap rounded-[4px] border border-[var(--card-border)] bg-surface-elevated px-[7px] py-0.5 font-[family-name:var(--font-mono)] text-[0.75rem] text-[var(--text-dim)]"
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
              className="deploy-run-link inline-flex items-center gap-1 rounded-[4px] border border-[rgb(var(--ae-warn-rgb)/0.3)] bg-[rgb(var(--ae-warn-rgb)/0.1)] px-2 py-0.5 text-[0.75rem] font-bold text-[var(--accent-amber)] no-underline transition-[background-color,border-color,color] duration-200 ease-out hover:border-[var(--accent-amber)] hover:bg-[rgb(var(--ae-warn-rgb)/0.2)] hover:text-ink motion-reduce:transition-none"
              title="Open GitHub Actions Run"
            >
              RUN LOGS ↗
            </a>
          )}
        </div>
        <div className="card-header-right flex items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <span
            className={`${m.badgeClass} ${cn(
              'rounded-[4px] border px-[0.8rem] py-[0.3rem] text-[0.75rem] font-extrabold tracking-[0.5px]',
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
        aria-label={`Deployment progress for ${m.repo ?? m.commit}`}
        className="mb-[0.6rem] gap-0"
      >
        <Progress.Track
          size="md"
          className="deploy-progress-bg h-2 rounded-[4px] border border-[var(--card-border)] bg-surface-elevated"
        >
          <Progress.Indicator
            tone="accent"
            className="deploy-progress-fill rounded-[4px] bg-[var(--accent-primary)] transition-[width] duration-400 ease-out motion-reduce:transition-none"
          />
        </Progress.Track>
      </Progress.Root>
      <div className="deploy-footer flex justify-between text-[0.75rem] text-ink-muted tabular-nums">
        <span>{m.footer}</span>
        <span>STARTED: {m.started}</span>
      </div>
    </div>
  );
});

export const CompactDeployCard = memo(function CompactDeployCard({ dep }: { readonly dep: DeploymentStatus }) {
  const m = compactDeployModel(dep);
  const stageKey = suffixToken(m.className);
  const badgeKey = suffixToken(m.badgeClass);
  return (
    <div
      className={`${m.className} ${cn(
        'mb-2 flex cursor-pointer items-center justify-between gap-3 rounded-[8px] border border-[var(--card-border)] bg-[var(--card-bg)] px-3.5 py-2 text-[0.8rem] transition-[background-color,border-color,transform] duration-200 ease-out hover:-translate-y-px hover:border-[var(--card-border-hover)] hover:bg-surface-elevated motion-reduce:transition-none motion-reduce:hover:translate-y-0',
        COMPACT_STAGE_CLASS[stageKey],
      )}`}
    >
      <span className="compact-commit font-[family-name:var(--font-mono)] font-bold text-[var(--accent-primary)]">
        {m.commit}
      </span>
      <span className="compact-title min-w-0 flex-1 truncate text-[var(--text-dim)]">{m.title}</span>
      <span
        className={`${m.badgeClass} ${cn(
          'rounded-[4px] px-2 py-0.5 text-[0.7rem] font-bold uppercase tracking-[0.5px]',
          COMPACT_BADGE_CLASS[badgeKey],
        )}`}
      >
        <GlyphText icon={m.badgeIcon} text={m.badgeText} />
      </span>
      <span className="compact-toggle text-[0.85rem] text-[var(--text-dim)]">▾</span>
    </div>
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
          icon={<span className="pulse-dot healthy" />}
          title={<span className="font-normal text-[var(--accent-emerald)]">ALL SERVICES IN SYNC // NO PENDING DEPLOYS</span>}
          action={<div className="text-ink-muted">FLUX RECONCILING</div>}
          className="deploy-idle-card border-[var(--card-border)] px-6 py-5 text-[0.85rem] text-ink-muted"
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
  const badge = deploys === null ? { icon: null, text: 'IN SYNC', className: 'section-badge' } : deployBadge(deploys);
  return (
    <span className={badge.className} id="deploy-count-badge">
      <GlyphText icon={badge.icon} text={badge.text} />
    </span>
  );
});
