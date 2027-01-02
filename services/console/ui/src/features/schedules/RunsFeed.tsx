import { Badge, type BadgeTone, Banner, Card, cn, Separator, Text } from '@aerial/ui';
import { memo } from 'react';
import type { ScheduleRun } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { useLiveNow } from '../../hooks/useLiveNow';
import { formatDuration, formatTimeAgo } from '../../lib/formatters';
import { QueryHighlight } from '../../lib/search';
import { linkableThread, runStatus } from './model';

const CHIP_TONE: Readonly<Record<string, BadgeTone>> = {
  'chip-completed': 'ok',
  'chip-running': 'accent',
  'chip-enqueued': 'warn',
  'chip-failed': 'danger',
};

/** Relative start time; a leaf on the shared 1s clock so the run card itself never re-renders on a tick. */
const RunAge = memo(function RunAge({ at }: { readonly at: string }) {
  return <Text as="span" size="xs" tone="muted" tabular className="run-time-badge shrink-0">{formatTimeAgo(at, useLiveNow())}</Text>;
});

/** One execution run, memoized on the reconciled run; highlights follow HighlightQuery. */
export const RunCard = memo(function RunCard({ run }: { readonly run: ScheduleRun }) {
  const status = runStatus(run.status);
  const thread = linkableThread(run.thread_id);
  return (
    <Card
      className={cn('run-card', `run-${status.key}`, 'gap-2.5')}
    >
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 max-md:flex-col max-md:items-start">
        <div className="run-header-left flex min-w-0 flex-wrap items-center gap-2.5">
          <Badge
            tone={CHIP_TONE[status.chipClass] ?? 'neutral'}
            className={cn('run-status-chip shrink-0', status.chipClass)}
          >
            <Glyph name={status.icon} /> {status.label}
          </Badge>
          <Text as="span" size="sm" weight="bold" className="min-w-0 wrap-break-word">
            <QueryHighlight text={run.title || 'Schedule Run'} />
          </Text>
          <Badge tone="neutral" className="shrink-0">
            {(run.schedule_type || 'cron').toUpperCase()}
          </Badge>
        </div>
        <div className="run-header-right flex shrink-0 flex-wrap items-center gap-2.5">
          {run.duration_ms ? (
            <Badge tone="accent" className="shrink-0">
              <Glyph name="timer" /> {formatDuration(run.duration_ms)}
            </Badge>
          ) : null}
          <RunAge at={run.started_at} />
        </div>
      </div>
      <div className="flex min-w-0 flex-col gap-1.5 border-l-2 border-border pl-3">
        <div className="max-h-20 min-w-0 overflow-y-auto overscroll-contain">
          <Text as="div" size="xs" className="whitespace-pre-wrap wrap-break-word">
            <QueryHighlight text={run.prompt || ''} />
          </Text>
        </div>
        {run.error ? (
          <Banner tone="danger" icon={null} role="group" aria-label="Run error" className="run-error-box mt-1.5">
            <Text as="span" size="sm" weight="bold" className="mr-1">ERROR:</Text>{' '}
            <Text as="span" size="sm" className="wrap-break-word">
              <QueryHighlight text={run.error} />
            </Text>
          </Banner>
        ) : null}
      </div>
      {thread === null ? null : (
        <>
          <Separator />
          <div className="run-card-footer flex min-w-0 items-center justify-between max-md:flex-col max-md:items-start max-md:gap-1">
            <Text as="span" size="xs" tone="accent" weight="bold" className="run-thread-link min-w-0 truncate">THREAD #{thread.slice(0, 8)}</Text>
          </div>
        </>
      )}
    </Card>
  );
});
