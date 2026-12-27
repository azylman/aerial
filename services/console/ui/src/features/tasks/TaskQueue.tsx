import { Badge, type BadgeTone, Card, cn } from '@aerial/ui';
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
        'relative gap-0 overflow-hidden rounded-[6px] border border-l-[3px] bg-[var(--card-elevated)] px-3 py-2.5 shadow-[var(--accent-glow)] transition-[border-color,box-shadow] duration-[250ms] ease-out hover:border-[var(--card-border-hover)] hover:shadow-[0_4px_12px_rgba(20,20,19,0.08)] motion-reduce:transition-none',
        isProcessing
          ? 'border-[var(--accent-primary)] border-l-[var(--accent-primary)] shadow-[0_0_0_1px_var(--accent-primary),0_4px_12px_rgb(var(--ae-accent-rgb)/0.08)]'
          : isPending
            ? 'border-[var(--accent-amber)] border-l-[var(--accent-primary)] shadow-[0_0_0_1px_rgb(var(--ae-warn-rgb)/0.25)]'
            : 'border-[var(--card-border)] border-l-[var(--accent-primary)]',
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
              'rounded-[4px] px-2 py-0.5 text-[0.75rem] font-bold uppercase leading-normal tracking-[0.5px]',
              trigger.css === 'discord' && 'border-[rgba(88,101,242,0.3)] bg-[rgba(88,101,242,0.1)] text-[#4752c4] dark:text-[#89b4fa]',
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
              className="task-retry-badge rounded-[4px] px-2 py-0.5 text-[0.75rem] font-bold leading-normal"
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
              'gap-1 rounded-[4px] px-2 py-[3px] text-[0.75rem] font-bold leading-normal tracking-[0.5px]',
              m.processing && 'border-[var(--accent-primary)]',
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
    <Card
      variant="glass"
      size="sm"
      className="task-idle-card flex-row items-center justify-between border-dashed border-[var(--card-border)] p-6 text-[0.85rem] tracking-[0.5px] text-ink-muted max-md:flex-col max-md:items-start max-md:gap-2"
    >
      <div className="idle-indicator flex items-center gap-2.5 text-ok">
        <span className="pulse-dot healthy" />
        <span>ALL WORKERS IDLE // NO PENDING TURNS</span>
      </div>
      <div>DISPATCH POLLING QUEUE (1s)</div>
    </Card>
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
