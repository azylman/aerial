import { Badge, type BadgeTone, Card, cn, StatusDot, Text } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { ActiveTaskStatus } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
import { TimerBadge } from '../../components/ElapsedTicker';
import { Glyph, GlyphText } from '../../components/Glyph';
import { getTriggerBadge } from '../../lib/formatters';
import { filterByAgent } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { type QueueCounts, queueBadge, queueCounts, taskCardModel } from './model';

const EMPTY_TASKS: readonly ActiveTaskStatus[] = Object.freeze([]);

const selectTasks = (s: ConsoleState): readonly ActiveTaskStatus[] => s.status.cluster.data?.active_tasks ?? EMPTY_TASKS;

const TRIGGER_TONE: Readonly<Record<string, BadgeTone>> = {
  discord: 'info',
  cron: 'warn',
  reminder: 'info',
  http: 'ok',
  vanadis: 'accent',
};

/**
 * One task row. Rows are memoized on the reconciled task object, so an unchanged poll renders
 * nothing; the running stopwatch lives in its own leaf and the 1s tick never reaches the row.
 */
export const TaskCard = memo(function TaskCard({ task }: { readonly task: ActiveTaskStatus }) {
  const m = taskCardModel(task);
  const trigger = getTriggerBadge(task.trigger_type);
  const isProcessing = m.cardClass.includes('processing');
  const isPending = m.cardClass.includes('pending');
  return (
    <Card
      interactive
      tone={isProcessing ? 'accent' : isPending ? 'warn' : 'default'}
      className={cn(
        m.cardClass,
        'gap-0',
      )}
    >
      <div className="task-card-header mb-3 flex flex-wrap items-center justify-between gap-3 max-md:flex-col max-md:items-start">
        <div className="task-meta-left flex min-w-0 flex-wrap items-center gap-3">
          <Badge
            tone={TRIGGER_TONE[trigger.css] ?? 'neutral'}
            size="sm"
            className={cn('task-trigger-badge', trigger.css)}
            data-trigger={trigger.css}
          >
            <Glyph name={trigger.icon} /> {trigger.text}
          </Badge>
          <AgentBadge agent={task.agent} />
          <Text as="span" size="sm" weight="bold" className="task-author">
            {m.author}
          </Text>
          {m.retry > 0 ? (
            <Badge
              tone="danger"
              size="sm"
              className="task-retry-badge"
              title="Retry Attempt"
            >
              <Glyph name="refresh" /> RETRY #{m.retry}
            </Badge>
          ) : null}
        </div>
        <div className="flex items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <Badge
            tone={m.processing ? 'accent' : 'warn'}
            size="sm"
            className={cn(m.pillClass, 'gap-1')}
          >
            <GlyphText icon={m.pillIcon} text={m.pillText} />
          </Badge>
        </div>
      </div>
      <Card variant="recessed" className="task-prompt-box my-3">
        <Text as="div" size="sm" mono className="line-clamp-3 wrap-anywhere break-words">
          &gt; {m.summary}
        </Text>
      </Card>
    </Card>
  );
});

function TaskIdleCard() {
  return (
    <div className="task-idle-card flex min-w-0 flex-row items-center justify-between gap-3.5 rounded-xl border border-dashed border-border px-4 py-3.5 text-left text-sm max-md:flex-col max-md:items-start max-md:gap-2">
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <span aria-hidden="true" className="inline-flex shrink-0 items-center text-ink-muted">
          <StatusDot tone="ok" />
        </span>
        <Text as="div" size="sm" tone="ok" className="min-w-0 flex-1">
          ALL WORKERS IDLE // NO PENDING TURNS
        </Text>
      </div>
      <Text as="div" size="sm" tone="muted" className="shrink-0">DISPATCH POLLING QUEUE (1s)</Text>
    </div>
  );
}

/** The active-task list, shared by the telemetry and tasks views. */
export const TaskQueue = memo(function TaskQueue() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const allTasks = useConsoleStore(selectTasks);
  const tasks = useMemo(() => filterByAgent(allTasks, selectedAgent), [allTasks, selectedAgent]);
  if (tasks.length === 0) return <TaskIdleCard />;
  return tasks.map((task) => <TaskCard key={task.id} task={task} />);
});

/** Running/queued counts as primitives: the badge re-renders only when a count changes. */
export function useQueueCounts(): QueueCounts {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const allTasks = useConsoleStore(selectTasks);
  return useMemo(() => queueCounts(filterByAgent(allTasks, selectedAgent)), [allTasks, selectedAgent]);
}

export const QueueBadge = memo(function QueueBadge({ id }: { readonly id: string }) {
  const badge = queueBadge(useQueueCounts());
  const tone: BadgeTone = badge.className.includes('active') || badge.className.includes('building') ? 'accent' : 'neutral';
  return (
    <Badge tone={tone} size="sm" className={badge.className} id={id}>
      <GlyphText icon={badge.icon} text={badge.text} />
    </Badge>
  );
});
