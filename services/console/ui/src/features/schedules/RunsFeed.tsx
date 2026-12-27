import { Badge, type BadgeTone, Card, cn } from '@aerial/ui';
import { memo } from 'react';
import type { ScheduleRun } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { useLiveNow } from '../../hooks/useLiveNow';
import { formatDuration, formatTimeAgo } from '../../lib/formatters';
import { QueryHighlight } from '../../lib/search';
import { linkableThread, runStatus } from './model';

const RUN_BORDER: Readonly<Record<string, string>> = {
  completed: 'border-l-[3px] border-l-[var(--accent-emerald)]',
  running: 'border-l-[3px] border-l-[var(--accent-primary)]',
  enqueued: 'border-l-[3px] border-l-[var(--accent-amber)]',
  failed: 'border-l-[3px] border-l-[var(--accent-crimson)]',
};

const CHIP_TONE: Readonly<Record<string, BadgeTone>> = {
  'chip-completed': 'ok',
  'chip-running': 'accent',
  'chip-enqueued': 'warn',
  'chip-failed': 'danger',
};

/** Relative start time; a leaf on the shared 1s clock so the run card itself never re-renders on a tick. */
const RunAge = memo(function RunAge({ at }: { readonly at: string }) {
  return <span className="run-time-badge text-[0.7rem] text-[var(--text-dim)] tabular-nums">{formatTimeAgo(at, useLiveNow())}</span>;
});

/** One execution run, memoized on the reconciled run; highlights follow HighlightQuery. */
export const RunCard = memo(function RunCard({ run }: { readonly run: ScheduleRun }) {
  const status = runStatus(run.status);
  const thread = linkableThread(run.thread_id);
  return (
    <Card
      variant="glass"
      size="sm"
      className={cn(
        'run-card',
        `run-${status.key}`,
        'gap-[0.65rem] rounded-[10px] border-[var(--card-border)] px-5 py-4 shadow-[var(--accent-glow)] transition-[border-color,box-shadow] duration-[250ms] ease-out hover:border-[var(--card-border-hover)] hover:shadow-[0_4px_12px_rgba(20,20,19,0.08)] motion-reduce:transition-none',
        RUN_BORDER[status.key],
      )}
    >
      <div className="run-card-header flex flex-wrap items-center justify-between gap-2 max-md:flex-col max-md:items-start">
        <div className="run-header-left flex min-w-0 flex-wrap items-center gap-[0.6rem]">
          <Badge
            tone={CHIP_TONE[status.chipClass] ?? 'neutral'}
            size="sm"
            className={cn(
              'run-status-chip',
              status.chipClass,
              'rounded-[4px] px-[7px] py-0.5 text-[0.68rem] font-extrabold uppercase leading-normal tracking-[0.5px]',
              status.chipClass === 'chip-running' && 'border-[var(--accent-primary)]',
              status.chipClass === 'chip-failed' && 'border-[var(--accent-crimson)]',
            )}
          >
            <Glyph name={status.icon} /> {status.label}
          </Badge>
          <span className="run-title min-w-0 text-[0.85rem] font-bold text-ink">
            <QueryHighlight text={run.title || 'Schedule Run'} />
          </span>
          <span className="run-type-tag rounded-[3px] border border-[var(--card-border)] bg-surface-elevated px-[5px] py-px text-[0.62rem] text-[var(--text-dim)]">
            {(run.schedule_type || 'cron').toUpperCase()}
          </span>
        </div>
        <div className="run-header-right flex items-center gap-[0.6rem]">
          {run.duration_ms ? (
            <Badge
              tone="accent"
              size="sm"
              className="run-duration-badge rounded-[4px] border-[rgb(var(--ae-accent-rgb)/0.25)] bg-[rgb(var(--ae-accent-rgb)/0.1)] px-1.5 py-0.5 text-[0.7rem] font-bold leading-normal tabular-nums"
            >
              <Glyph name="timer" /> {formatDuration(run.duration_ms)}
            </Badge>
          ) : null}
          <RunAge at={run.started_at} />
        </div>
      </div>
      <div className="run-prompt-preview rounded-[6px] border border-[var(--card-border)] bg-surface-elevated px-[0.8rem] py-[0.6rem] text-[0.78rem] leading-[1.45] text-ink">
        <div className="run-prompt-text max-h-[80px] overflow-y-auto whitespace-pre-wrap break-words">
          <QueryHighlight text={run.prompt || ''} />
        </div>
        {run.error ? (
          <div className="run-error-box mt-[0.4rem] rounded-[4px] border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.08)] px-[0.6rem] py-[0.4rem] text-[0.72rem] text-danger">
            <span className="run-error-label mr-1 font-bold">ERROR:</span>{' '}
            <span className="run-error-text">
              <QueryHighlight text={run.error} />
            </span>
          </div>
        ) : null}
      </div>
      {thread === null ? null : (
        <div className="run-card-footer flex items-center justify-between border-t border-[var(--card-border)] pt-2 text-[0.68rem] text-[var(--text-dim)] max-md:flex-col max-md:items-start max-md:gap-1">
          <span className="run-thread-link font-bold text-accent">THREAD #{thread.slice(0, 8)}</span>
        </div>
      )}
    </Card>
  );
});
