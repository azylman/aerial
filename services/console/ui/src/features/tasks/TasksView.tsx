import { Card, cn } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { ActiveTaskStatus, ServiceStatus } from '../../api/types';
import { Icon } from '../../components/Icon';
import { filterByAgent, permetScore } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { queueKpis } from './model';
import { QueueBadge, TaskQueue, useQueueCounts } from './TaskQueue';

const EMPTY_TASKS: readonly ActiveTaskStatus[] = Object.freeze([]);

const selectTasks = (s: ConsoleState): readonly ActiveTaskStatus[] => s.status.cluster.data?.active_tasks ?? EMPTY_TASKS;
const selectServices = (s: ConsoleState): readonly ServiceStatus[] | null => s.status.cluster.data?.services ?? null;

const SUMMARY_CARD_CLASS =
  'summary-card gap-0 border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.85rem] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] transition-[border-color,box-shadow,transform] duration-300 hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] motion-reduce:transition-none motion-reduce:hover:translate-y-0';

const SUMMARY_LABEL_CLASS = 'summary-label mb-2 block text-[0.7rem] font-bold tracking-[1px] text-ink-muted';
const SUMMARY_VALUE_CLASS =
  'summary-value font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'summary-sub mt-[0.4rem] block text-[0.7rem] text-[var(--text-dim)]';

// Summary cards keep whitespace between their spans, so label, value and sub-label wrap and
// space as separate words.

/** Queue concurrency and backlog cards; subscribes to the two counts only. */
const QueueKpis = memo(function QueueKpis() {
  const kpis = queueKpis(useQueueCounts());
  const workersToneClass = kpis.workersClass.includes('text-cyan') ? 'text-accent' : 'text-ok';
  return (
    <>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <span className={SUMMARY_LABEL_CLASS}>Queue Concurrency</span>
        {' '}
        <span className={`${kpis.workersClass} ${cn(SUMMARY_VALUE_CLASS, workersToneClass)}`}>{kpis.workers}</span>
        {' '}
        <span className={SUMMARY_SUB_CLASS}>{kpis.workersSub}</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <span className={SUMMARY_LABEL_CLASS}>Queued Backlog</span>
        {' '}
        <span className={cn(SUMMARY_VALUE_CLASS, 'text-warn')}>{kpis.queued}</span>
        {' '}
        <span className={SUMMARY_SUB_CLASS}>FIFO DISPATCH READY</span>
      </Card>
    </>
  );
});

/** Live cluster health KPI derived from service statuses. */
const ClusterHealthKpi = memo(function ClusterHealthKpi() {
  const services = useConsoleStore(selectServices);
  const score = useMemo(() => permetScore(services), [services]);
  const valueClass =
    score.tone === 'warning'
      ? cn(SUMMARY_VALUE_CLASS, 'text-danger')
      : score.tone === 'stable'
        ? cn(SUMMARY_VALUE_CLASS, 'text-warn')
        : cn(SUMMARY_VALUE_CLASS, 'text-ok');
  const subLabel = services === null ? 'Awaiting cluster status' : `${score.percent}% services healthy`;
  return (
    <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
      <span className={SUMMARY_LABEL_CLASS}>Cluster Health</span>
      {' '}
      <span className={valueClass}>{score.label}</span>
      {' '}
      <span className={SUMMARY_SUB_CLASS}>{subLabel}</span>
    </Card>
  );
});

/** Live count of active tasks currently retrying, filtered by selectedAgent. */
const RetryingTurnsKpi = memo(function RetryingTurnsKpi() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const allTasks = useConsoleStore(selectTasks);
  const retrying = useMemo(
    () => filterByAgent(allTasks, selectedAgent).filter((t) => (Number(t.retry_count) || 0) > 0).length,
    [allTasks, selectedAgent],
  );
  return (
    <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
      <span className={SUMMARY_LABEL_CLASS}>Retrying Turns</span>
      {' '}
      <span className={cn(SUMMARY_VALUE_CLASS, retrying > 0 ? 'text-warn' : 'text-ok')}>
        {retrying} RETRYING
      </span>
      {' '}
      <span className={SUMMARY_SUB_CLASS}>{retrying > 0 ? 'Active retry backoff' : 'No retries in progress'}</span>
    </Card>
  );
});

/** The ACTIVE TASKS dashboard (#tasks-view). */
export default function TasksView() {
  return (
    <>
      <section className="summary-bar mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2">
        <QueueKpis />
        <ClusterHealthKpi />
        <RetryingTurnsKpi />
      </section>

      <section className="active-tasks-section mb-10 border-b border-dashed border-[var(--card-border)] pb-6">
        <div className="section-title-bar mb-4 flex items-center justify-between border-b-[0.5px] border-[var(--ae-glass-hairline)] pb-2">
          <div className="section-title flex items-center gap-2.5">
            <span className="title-icon text-[1.1rem]">
              <Icon name="bolt" />
            </span>
            <h2 className="font-[family-name:var(--font-heading)] text-[1.1rem] font-bold tracking-[0.5px] text-ink">
              Live Dispatch Stream
            </h2>
          </div>
          <QueueBadge id="tasks-view-badge" />
        </div>
        <div className="active-tasks-container flex flex-col gap-4">
          <TaskQueue />
        </div>
      </section>
    </>
  );
}
