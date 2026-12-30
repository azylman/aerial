import { Badge, type BadgeTone, Card, cn, EmptyState } from '@aerial/ui';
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
      variant="elevated"
      size="sm"
      className={cn(
        m.cardClass,
        'gap-0 rounded-[6px] border-l-[3px] px-3 py-2.5 transition-[border-color,box-shadow] duration-[250ms] ease-out hover:border-accent/45 hover:shadow-[var(--ae-card-shadow-hover)] motion-reduce:transition-none',
        isProcessing
          ? 'border-accent border-l-accent'
          : isPending
            ? 'border-warn border-l-warn'
            : 'border-l-accent',
      )}
    >
      <div className="task-card-header mb-3 flex flex-wrap items-center justify-between gap-3 max-md:flex-col max-md:items-start">
        <div className="task-meta-left flex min-w-0 flex-wrap items-center gap-3">
          <Badge
            tone={TRIGGER_TONE[trigger.css] ?? 'neutral'}
            size="sm"
            className={cn(
              'task-trigger-badge',
              trigger.css,
              'rounded-[4px] font-bold uppercase tracking-[0.5px]',
            )}
            data-trigger={trigger.css}
          >
            <Glyph name={trigger.icon} /> {trigger.text}
          </Badge>
          <AgentBadge agent={task.agent} />
          <span className="task-author font-[family-name:var(--font-heading)] text-[0.85rem] font-bold text-ink">
            {m.author}
          </span>
          {m.retry > 0 ? (
            <Badge
              tone="danger"
              size="sm"
              className="task-retry-badge rounded-[4px] font-bold"
              title="Retry Attempt"
            >
              <Glyph name="refresh" /> RETRY #{m.retry}
            </Badge>
          ) : null}
        </div>
        <div className="card-header-right flex items-center gap-2">
          {m.timerStart === null ? null : <TimerBadge startedAt={m.timerStart} />}
          <Badge
            tone={m.processing ? 'accent' : 'warn'}
            size="sm"
            className={cn(
              m.pillClass,
              'gap-1 rounded-[4px] font-bold tracking-[0.5px]',
            )}
          >
            <GlyphText icon={m.pillIcon} text={m.pillText} />
          </Badge>
        </div>
      </div>
      <div className="task-prompt-box my-3 line-clamp-3 max-h-[4.8rem] overflow-hidden rounded-r-[6px] border border-l-[3px] border-[var(--card-border)] border-l-[var(--accent-primary)] bg-surface-elevated px-4 py-3 font-[family-name:var(--font-mono)] text-[0.82rem] leading-[1.45] text-ink [overflow-wrap:anywhere] break-words">
        &gt; {m.summary}
      </div>
    </Card>
  );
});

function TaskIdleCard() {
  return (
    <EmptyState
      variant="dashed"
      layout="horizontal"
      size="md"
      icon={<span className="pulse-dot healthy" />}
      title={<span className="font-normal text-ok">ALL WORKERS IDLE // NO PENDING TURNS</span>}
      action={<div className="text-ink-muted">DISPATCH POLLING QUEUE (1s)</div>}
      className="task-idle-card p-6 text-[0.85rem] tracking-[0.5px] max-md:flex-col max-md:items-start max-md:gap-2"
    />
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
    <Badge
      tone={tone}
      size="sm"
      className={cn(badge.className, 'rounded-[4px] px-2.5 py-1 text-[0.75rem] font-bold leading-normal')}
      id={id}
    >
      <GlyphText icon={badge.icon} text={badge.text} />
    </Badge>
  );
});
