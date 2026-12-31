import { Card, cn, Heading, Icon, Text } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { ActiveTaskStatus, ServiceStatus } from '../../api/types';
import { filterByAgent, permetScore } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { queueKpis } from './model';
import { QueueBadge, TaskQueue, useQueueCounts } from './TaskQueue';

const EMPTY_TASKS: readonly ActiveTaskStatus[] = Object.freeze([]);

const selectTasks = (s: ConsoleState): readonly ActiveTaskStatus[] => s.status.cluster.data?.active_tasks ?? EMPTY_TASKS;
const selectServices = (s: ConsoleState): readonly ServiceStatus[] | null => s.status.cluster.data?.services ?? null;

const SUMMARY_CARD_CLASS = 'gap-0';

const SUMMARY_LABEL_CLASS = 'mb-2 block';
const SUMMARY_VALUE_CLASS = 'font-sans text-2xl font-extrabold tracking-wide text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'mt-1.5 block';

// Summary cards keep whitespace between their spans, so label, value and sub-label wrap and
// space as separate words.

/** Queue concurrency and backlog cards; subscribes to the two counts only. */
const QueueKpis = memo(function QueueKpis() {
  const kpis = queueKpis(useQueueCounts());
  return (
    <>
      <Card interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>Queue Concurrency</Text>
        {' '}
        <span className={cn(SUMMARY_VALUE_CLASS, kpis.workersClass)}>{kpis.workers}</span>
        {' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>{kpis.workersSub}</Text>
      </Card>
      <Card interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>Queued Backlog</Text>
        {' '}
        <span className={cn(SUMMARY_VALUE_CLASS, 'text-warn')}>{kpis.queued}</span>
        {' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>FIFO DISPATCH READY</Text>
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
    <Card interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
      <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>Cluster Health</Text>
      {' '}
      <span className={valueClass}>{score.label}</span>
      {' '}
      <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>{subLabel}</Text>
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
    <Card interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
      <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>Retrying Turns</Text>
      {' '}
      <span className={cn(SUMMARY_VALUE_CLASS, retrying > 0 ? 'text-warn' : 'text-ok')}>
        {retrying} RETRYING
      </span>
      {' '}
      <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>{retrying > 0 ? 'Active retry backoff' : 'No retries in progress'}</Text>
    </Card>
  );
});

/** The ACTIVE TASKS dashboard (#tasks-view). */
export default function TasksView() {
  return (
    <>
      <section
        aria-label="Task metrics"
        className="mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2"
      >
        <QueueKpis />
        <ClusterHealthKpi />
        <RetryingTurnsKpi />
      </section>

      <section className="active-tasks-section mb-10 border-b border-dashed border-border pb-6">
        <div className="mb-4 flex items-center justify-between border-b border-border pb-2">
          <div className="flex items-center gap-2.5">
            <span className="text-lg">
              <Icon name="bolt" size={14} />
            </span>
            <Heading level={2} size="lg">
              Live Dispatch Stream
            </Heading>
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
