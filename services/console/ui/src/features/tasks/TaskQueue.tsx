import { Badge, Banner, cn, StatusDot, type StatusDotTone, Text } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { ActiveTaskStatus } from '../../api/types';
import { ElapsedTicker } from '../../components/ElapsedTicker';
import { GlyphText } from '../../components/Glyph';
import { filterByAgent } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { type QueueCounts, queueBadge, queueCounts, taskCardModel } from './model';

const EMPTY_TASKS: readonly ActiveTaskStatus[] = Object.freeze([]);

const selectTasks = (s: ConsoleState): readonly ActiveTaskStatus[] => s.status.cluster.data?.active_tasks ?? EMPTY_TASKS;

/**
 * One task row. Rows are memoized on the reconciled task object, so an unchanged poll renders
 * nothing; the running stopwatch lives in its own leaf and the 1s tick never reaches the row.
 */
export const TaskCard = memo(function TaskCard({
  task,
  showAgent,
}: {
  readonly task: ActiveTaskStatus;
  readonly showAgent: boolean;
}) {
  const m = taskCardModel(task);
  const dotTone: StatusDotTone = m.processing ? 'accent' : m.status === 'pending' ? 'warn' : 'neutral';
  return (
    <div
      className={cn(m.cardClass, 'flex min-w-0 flex-col gap-1.5 py-3 first:pt-0 last:pb-0')}
      data-status={m.status}
      data-trigger={m.triggerType}
      data-agent={m.agentNorm}
    >
      <div className="flex min-w-0 items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <StatusDot tone={dotTone} pulse={m.processing} />
          <Text as="span" size="sm" weight="semibold" truncate className="task-author min-w-0">
            {m.label}
          </Text>
          {showAgent ? (
            <Text as="span" size="xs" tone="muted" className="task-agent shrink-0">
              {m.agentLabel}
            </Text>
          ) : null}
          {m.retry > 0 ? (
            <Badge tone="danger" className="task-retry-badge">
              Retry #{m.retry}
            </Badge>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {m.timerStart !== null ? (
            <ElapsedTicker startedAt={m.timerStart} />
          ) : (
            <Text as="span" size="xs" tone="muted" mono tabular className="task-status-label">
              {m.statusLabel}
            </Text>
          )}
        </div>
      </div>
      {m.message !== null ? (
        <div className="ml-4 border-l-2 border-border pl-2.5">
          <Text
            as="p"
            size="sm"
            tone="muted"
            className="task-prompt-box line-clamp-2 min-w-0 break-words"
          >
            {m.message}
          </Text>
        </div>
      ) : null}
    </div>
  );
});

function TaskIdleCard() {
  return (
    <Banner tone="ok" role="status" icon={<StatusDot tone="ok" />} className="task-idle-card">
      <div className="flex w-full min-w-0 flex-row items-center justify-between gap-3.5 max-md:flex-col max-md:items-start max-md:gap-2">
        <Text as="div" size="sm" tone="ok" className="min-w-0 flex-1">
          ALL WORKERS IDLE // NO PENDING TURNS
        </Text>
        <Text as="div" size="sm" tone="muted" className="shrink-0 max-md:shrink">
          DISPATCH POLLING QUEUE (1s)
        </Text>
      </div>
    </Banner>
  );
}

/** The active-task list, shared by the telemetry and tasks views. */
export const TaskQueue = memo(function TaskQueue() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const allTasks = useConsoleStore(selectTasks);
  const tasks = useMemo(() => filterByAgent(allTasks, selectedAgent), [allTasks, selectedAgent]);
  const showAgent = selectedAgent === 'all';
  if (tasks.length === 0) return <TaskIdleCard />;
  return (
    <div className="flex min-w-0 flex-col divide-y divide-border">
      {tasks.map((task) => (
        <TaskCard key={task.id} task={task} showAgent={showAgent} />
      ))}
    </div>
  );
});

/** Running/queued counts as primitives: the badge re-renders only when a count changes. */
export function useQueueCounts(): QueueCounts {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const allTasks = useConsoleStore(selectTasks);
  return useMemo(() => queueCounts(filterByAgent(allTasks, selectedAgent)), [allTasks, selectedAgent]);
}

export const QueueBadge = memo(function QueueBadge({ id }: { readonly id: string }) {
  const badge = queueBadge(useQueueCounts());
  return (
    <Badge
      tone={badge.tone}
      role="status"
      aria-live="polite"
      aria-atomic="true"
      id={id}
    >
      <GlyphText icon={badge.icon} text={badge.text} />
    </Badge>
  );
});
