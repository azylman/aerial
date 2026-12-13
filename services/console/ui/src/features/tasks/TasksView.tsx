import { memo, useMemo } from 'react';
import type { ActiveTaskStatus, ServiceStatus } from '../../api/types';
import { Icon } from '../../components/Icon';
import { filterByAgent, permetScore } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import '../../styles/sections.css';
import { queueKpis } from './model';
import { QueueBadge, TaskQueue, useQueueCounts } from './TaskQueue';
import './tasks.css';

const EMPTY_TASKS: readonly ActiveTaskStatus[] = Object.freeze([]);

const selectTasks = (s: ConsoleState): readonly ActiveTaskStatus[] => s.status.cluster.data?.active_tasks ?? EMPTY_TASKS;
const selectServices = (s: ConsoleState): readonly ServiceStatus[] | null => s.status.cluster.data?.services ?? null;

// Summary cards keep whitespace between their spans, so label, value and sub-label wrap and
// space as separate words.

/** Queue concurrency and backlog cards; subscribes to the two counts only. */
const QueueKpis = memo(function QueueKpis() {
  const kpis = queueKpis(useQueueCounts());
  return (
    <>
      <div className="summary-card">
        <span className="summary-label">Queue Concurrency</span>
        {' '}
        <span className={kpis.workersClass}>{kpis.workers}</span>
        {' '}
        <span className="summary-sub">{kpis.workersSub}</span>
      </div>
      <div className="summary-card">
        <span className="summary-label">Queued Backlog</span>
        {' '}
        <span className="summary-value kpi-queued">{kpis.queued}</span>
        {' '}
        <span className="summary-sub">FIFO DISPATCH READY</span>
      </div>
    </>
  );
});

/** Live cluster health KPI derived from service statuses. */
const ClusterHealthKpi = memo(function ClusterHealthKpi() {
  const services = useConsoleStore(selectServices);
  const score = useMemo(() => permetScore(services), [services]);
  const valueClass =
    score.tone === 'warning'
      ? 'summary-value text-danger'
      : score.tone === 'stable'
        ? 'summary-value text-warning'
        : 'summary-value text-success';
  const subLabel = services === null ? 'Awaiting cluster status' : `${score.percent}% services healthy`;
  return (
    <div className="summary-card">
      <span className="summary-label">Cluster Health</span>
      {' '}
      <span className={valueClass}>{score.label}</span>
      {' '}
      <span className="summary-sub">{subLabel}</span>
    </div>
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
    <div className="summary-card">
      <span className="summary-label">Retrying Turns</span>
      {' '}
      <span className={retrying > 0 ? 'summary-value text-warning' : 'summary-value text-success'}>
        {retrying} RETRYING
      </span>
      {' '}
      <span className="summary-sub">{retrying > 0 ? 'Active retry backoff' : 'No retries in progress'}</span>
    </div>
  );
});

/** The ACTIVE TASKS dashboard (#tasks-view). */
export default function TasksView() {
  return (
    <>
      <section className="summary-bar">
        <QueueKpis />
        <ClusterHealthKpi />
        <RetryingTurnsKpi />
      </section>

      <section className="active-tasks-section">
        <div className="section-title-bar">
          <div className="section-title">
            <span className="title-icon">
              <Icon name="bolt" />
            </span>
            <h2>Live Dispatch Stream</h2>
          </div>
          <QueueBadge id="tasks-view-badge" />
        </div>
        <div className="active-tasks-container">
          <TaskQueue />
        </div>
      </section>
    </>
  );
}
