import { Badge, type BadgeTone, Banner, Card, type CardProps, cn } from '@aerial/ui';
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
      interactive
      tone={RUN_TONE[status.key] ?? 'default'}
      className={cn('run-card', `run-${status.key}`, 'gap-2.5')}
    >
      <div className="run-card-header flex flex-wrap items-center justify-between gap-2 max-md:flex-col max-md:items-start">
        <div className="run-header-left flex min-w-0 flex-wrap items-center gap-2.5">
          <Badge
            tone={CHIP_TONE[status.chipClass] ?? 'neutral'}
            size="sm"
            className={cn('run-status-chip', status.chipClass)}
          >
            <Glyph name={status.icon} /> {status.label}
          </Badge>
          <span className="run-title min-w-0 text-sm font-bold text-ink">
            <QueryHighlight text={run.title || 'Schedule Run'} />
          </span>
          <Badge tone="neutral" size="sm" className="run-type-tag">
            {(run.schedule_type || 'cron').toUpperCase()}
          </Badge>
        </div>
        <div className="run-header-right flex items-center gap-2.5">
          {run.duration_ms ? (
            <Badge tone="accent" size="sm" className="run-duration-badge tabular-nums">
              <Glyph name="timer" /> {formatDuration(run.duration_ms)}
            </Badge>
          ) : null}
          <RunAge at={run.started_at} />
        </div>
      </div>
      <Card variant="recessed" className="run-prompt-preview">
        <div className="run-prompt-text max-h-[80px] overflow-y-auto text-xs leading-normal whitespace-pre-wrap break-words text-ink">
          <QueryHighlight text={run.prompt || ''} />
        </div>
        {run.error ? (
          <Banner tone="danger" icon={null} role="group" className="run-error-box mt-1.5">
            <span className="run-error-label mr-1 font-bold">ERROR:</span>{' '}
            <span className="run-error-text">
              <QueryHighlight text={run.error} />
            </span>
          </Banner>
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
