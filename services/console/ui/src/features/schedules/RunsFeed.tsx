import { Badge, type BadgeTone, Card, type CardProps, cn } from '@aerial/ui';
import { memo } from 'react';
import type { ScheduleRun } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { useLiveNow } from '../../hooks/useLiveNow';
import { formatDuration, formatTimeAgo } from '../../lib/formatters';
import { QueryHighlight } from '../../lib/search';
import { linkableThread, runStatus } from './model';

const RUN_TONE: Readonly<Record<string, NonNullable<CardProps['tone']>>> = {
  completed: 'ok',
  running: 'accent',
  enqueued: 'warn',
  failed: 'danger',
};

const CHIP_TONE: Readonly<Record<string, BadgeTone>> = {
  'chip-completed': 'ok',
  'chip-running': 'accent',
  'chip-enqueued': 'warn',
  'chip-failed': 'danger',
};

/** Relative start time; a leaf on the shared 1s clock so the run card itself never re-renders on a tick. */
const RunAge = memo(function RunAge({ at }: { readonly at: string }) {
  return <span className="run-time-badge text-xs text-ink-muted tabular-nums">{formatTimeAgo(at, useLiveNow())}</span>;
});

/** One execution run, memoized on the reconciled run; highlights follow HighlightQuery. */
export const RunCard = memo(function RunCard({ run }: { readonly run: ScheduleRun }) {
  const status = runStatus(run.status);
  const thread = linkableThread(run.thread_id);
  return (
    <Card
      size="sm"
      interactive
      tone={RUN_TONE[status.key] ?? 'default'}
      className={cn(
        'run-card',
        `run-${status.key}`,
        status.key === 'running' && 'motion-ready:animate-[pulse-border_1.5s_infinite_alternate]',
        'gap-[0.65rem] transition-[border-color,box-shadow] duration-[250ms] ease-out motion-reduce:transition-none',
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
              status.chipClass === 'chip-running' && 'motion-ready:animate-[pulse-border_1.2s_infinite_alternate]',
            )}
          >
            <Glyph name={status.icon} /> {status.label}
          </Badge>
          <span className="run-title min-w-0 text-sm font-bold text-ink">
            <QueryHighlight text={run.title || 'Schedule Run'} />
          </span>
          <span className="run-type-tag rounded-sm border border-border bg-surface-elevated px-[5px] py-px text-xs text-ink-muted">
            {(run.schedule_type || 'cron').toUpperCase()}
          </span>
        </div>
        <div className="run-header-right flex items-center gap-[0.6rem]">
          {run.duration_ms ? (
            <Badge tone="accent" size="sm" className="run-duration-badge tabular-nums">
              <Glyph name="timer" /> {formatDuration(run.duration_ms)}
            </Badge>
          ) : null}
          <RunAge at={run.started_at} />
        </div>
      </div>
      <Card variant="inset" padding="xs" className="run-prompt-preview">
        <div className="run-prompt-text max-h-[80px] overflow-y-auto text-xs leading-normal whitespace-pre-wrap break-words text-ink">
          <QueryHighlight text={run.prompt || ''} />
        </div>
        {run.error ? (
          <div className="run-error-box mt-[0.4rem] rounded-sm border border-danger bg-danger-soft px-[0.6rem] py-[0.4rem] text-xs text-danger">
            <span className="run-error-label mr-1 font-bold">ERROR:</span>{' '}
            <span className="run-error-text">
              <QueryHighlight text={run.error} />
            </span>
          </div>
        ) : null}
      </Card>
      {thread === null ? null : (
        <div className="run-card-footer flex items-center justify-between border-t border-border pt-2 text-xs text-ink-muted max-md:flex-col max-md:items-start max-md:gap-1">
          <span className="run-thread-link font-bold text-accent">THREAD #{thread.slice(0, 8)}</span>
        </div>
      )}
    </Card>
  );
});
