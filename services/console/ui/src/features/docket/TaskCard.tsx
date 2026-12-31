import { Badge, type BadgeTone, Card, cn, Text } from '@aerial/ui';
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
      className={cn('docket-status', `docket-status-${status}`)}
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
    <Card
      interactive
      render={
        <button
          type="button"
          data-task-id={task.id}
          onClick={() => openTask(task.id)}
        />
      }
      className="docket-card grid w-full grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1.5 sm:grid-cols-[auto_minmax(0,1fr)_auto]"
    >
      <Text as="span" size="xs" tone="accent" mono tabular className="docket-card-id">
        #{task.id}
      </Text>
      <Text as="span" size="sm" weight="semibold" className="docket-card-title min-w-0 wrap-anywhere">
        {task.title || 'Untitled task'}
      </Text>
      <span className="docket-card-meta col-span-2 flex min-w-0 flex-wrap gap-1.5 sm:col-span-1">
        <StatusChip status={task.status} />
        {blockers > 0 ? (
          <Badge tone="warn" size="sm" className="docket-blocked">
            BLOCKED BY {blockers}
          </Badge>
        ) : null}
      </span>
    </Card>
  );
});
