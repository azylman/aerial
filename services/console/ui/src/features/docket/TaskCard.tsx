import { Badge, type BadgeTone, cn } from '@aerial/ui';
import { memo } from 'react';
import type { DocketTaskSummaryDTO } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { blockedByCount, statusLabel } from './model';

/** Opens (or retargets) the drawer on a task. */
export function openTask(id: number): void {
  useConsoleStore.getState().openDrawer({ kind: 'task', id });
}

const STATUS_TONE: Readonly<Record<string, BadgeTone>> = {
  open: 'accent',
  completed: 'ok',
};

/** Status chip shared by the cards, the drawer and the graph nodes. */
export function StatusChip({ status }: { readonly status: string }) {
  const tone = STATUS_TONE[status] ?? 'neutral';
  return (
    <Badge
      tone={tone}
      size="sm"
      className={cn(
        'docket-status',
        `docket-status-${status}`,
        'px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.66rem] font-bold leading-normal tracking-[0.04em]',
      )}
    >
      {statusLabel(status)}
    </Badge>
  );
}

/** The card fields both the list (TaskSummary) and search hits (ScoredTaskSummary) carry. */
export type CardTask = Pick<DocketTaskSummaryDTO, 'id' | 'title' | 'status' | 'blocked_by'>;

/** One task row; memoized on the reconciled task, so unchanged polls skip it. */
export const TaskCard = memo(function TaskCard({ task }: { readonly task: CardTask }) {
  const blockers = blockedByCount(task);
  return (
    <button
      type="button"
      className="docket-card grid min-h-[44px] w-full cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-[0.4rem] rounded-xl border border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.85rem] text-left font-[inherit] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] transition-[border-color,box-shadow] duration-200 ease-out hover:border-accent/50 hover:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] focus-visible:border-accent/50 focus-visible:shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] focus-visible:outline-none sm:grid-cols-[auto_minmax(0,1fr)_auto] motion-reduce:transition-none"
      data-task-id={task.id}
      onClick={() => openTask(task.id)}
    >
      <span className="docket-card-id font-[family-name:var(--font-mono)] text-[0.78rem] text-accent tabular-nums">
        #{task.id}
      </span>
      <span className="docket-card-title min-w-0 font-semibold [overflow-wrap:anywhere]">
        {task.title || 'Untitled task'}
      </span>
      <span className="docket-card-meta col-span-2 flex min-w-0 flex-wrap gap-1.5 sm:col-span-1">
        <StatusChip status={task.status} />
        {blockers > 0 ? (
          <Badge
            tone="warn"
            size="sm"
            className="docket-blocked px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.66rem] font-bold leading-normal tracking-[0.04em]"
          >
            BLOCKED BY {blockers}
          </Badge>
        ) : null}
      </span>
    </button>
  );
});
