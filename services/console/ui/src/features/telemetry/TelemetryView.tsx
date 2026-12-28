import { Accordion, Badge, type BadgeTone, Button, Card, type CardProps, cn, EmptyState } from '@aerial/ui';
import { memo, useEffect, useMemo, useState } from 'react';
import type { CronSchedule, OneShotSchedule, VanadisBuildDTO, VanadisChunkDTO } from '../../api/types';
import { Icon, type IconName } from '../../components/Icon';
import {
  buildsPanelState,
  compareBuilds,
  computeBuildChunkStats,
  getBuildStatusBadgeInfo,
} from '../../lib/builds';
import { formatTimestamp } from '../../lib/formatters';
import { buildsBadgeCount, filterByAgent, permetScore, schedulesBadgeCount, tasksBadgeCount } from '../../store/selectors';
import { useConsoleStore } from '../../store/store';
import { QueueBadge, TaskQueue } from '../tasks/TaskQueue';
import { BuildDagGraph } from '../builds/BuildDetail';
import { resolveBuildDetail } from '../builds/model';
import { syncBuildDetail } from '../builds/data';
import { DeployBadge, Deployments } from './Deployments';
import { HealthyCount, ServicesGrid } from './ServicesGrid';

const expandTasks = (): void => useConsoleStore.getState().setActiveTab('tasks');
const viewAllBuilds = (): void => useConsoleStore.getState().setActiveTab('builds');
const viewSchedules = (): void => useConsoleStore.getState().setActiveTab('schedules');

const EMPTY_BUILDS: readonly VanadisBuildDTO[] = Object.freeze([]);
const EMPTY_CHUNKS: readonly VanadisChunkDTO[] = Object.freeze([]);
const EMPTY_CRONS: readonly CronSchedule[] = Object.freeze([]);
const EMPTY_ONE_SHOTS: readonly OneShotSchedule[] = Object.freeze([]);

const BENTO_CELL_CLASS =
  'mb-0 box-border flex min-w-0 flex-col gap-0 p-5 transition-[border-color] duration-200 ease-out hover:border-[var(--card-border-hover)] motion-reduce:transition-none';

const SECTION_HEADER_CLASS =
  'section-title-bar section-header mb-4 flex flex-wrap items-center justify-between gap-2 border-b-[0.5px] border-[var(--ae-glass-hairline)] pb-2';

const SECTION_TITLE_CLASS = 'section-title flex min-w-0 items-center gap-[0.6rem]';
const SECTION_HEADING_CLASS = 'font-[family-name:var(--font-heading)] text-[1.1rem] font-bold tracking-[0.5px] text-ink';
const SECTION_ACTIONS_CLASS = 'section-actions section-header-actions flex shrink-0 items-center gap-2';

const EXPAND_BTN_CLASS =
  'task-inspect-btn expand-tasks-btn h-auto min-h-0 shrink-0 cursor-pointer gap-[0.35rem] rounded-[6px] border border-[var(--border-glow)] bg-surface-elevated px-[10px] py-1 font-[family-name:var(--font-mono)] text-[0.72rem] font-bold text-ink hover:border-[var(--card-border-hover)] hover:bg-surface';

const OVERVIEW_STATUS_TONE: Readonly<Record<string, BadgeTone>> = {
  running: 'warn',
  queued: 'neutral',
  completed: 'ok',
  failed: 'danger',
  cancelled: 'neutral',
};

const OVERVIEW_STATUS_CLASS: Readonly<Record<string, string>> = {
  running: 'border-[rgb(var(--ae-warn-rgb)/0.3)] bg-[rgb(var(--ae-warn-rgb)/0.12)] text-[var(--accent-amber)]',
  queued: 'border-[var(--card-border)] bg-surface-elevated text-[var(--text-dim)]',
  completed: 'border-[rgb(var(--ae-ok-rgb)/0.3)] bg-[rgb(var(--ae-ok-rgb)/0.12)] text-[var(--accent-emerald)]',
  failed: 'border-[rgb(var(--ae-danger-rgb)/0.3)] bg-[rgb(var(--ae-danger-rgb)/0.12)] text-[var(--accent-crimson)]',
  cancelled: 'border-[var(--card-border)] bg-surface-elevated text-ink-muted',
};

const OVERVIEW_LOADING_CLASS =
  'overview-build-loading box-border flex items-center justify-center gap-2 rounded-[6px] border border-dashed border-[var(--card-border)] bg-surface-elevated px-4 py-[0.85rem] text-center font-[family-name:var(--font-mono)] text-[0.8rem] text-[var(--text-dim)]';

const OVERVIEW_EMPTY_CLASS =
  'overview-build-empty box-border rounded-[6px] border border-dashed border-[var(--card-border)] bg-surface-elevated px-4 py-[0.85rem] text-center font-[family-name:var(--font-mono)] text-[0.8rem] text-ink-muted';

const OVERVIEW_ERROR_CLASS =
  'overview-build-error box-border rounded-[6px] border border-dashed border-[rgb(var(--ae-danger-rgb)/0.3)] bg-[rgb(var(--ae-danger-rgb)/0.05)] px-4 py-[0.85rem] text-center font-[family-name:var(--font-mono)] text-[0.8rem] text-[var(--accent-crimson)]';

const OVERVIEW_IDLE_CLASS =
  'overview-idle-row rounded-[10px] border border-dashed border-border bg-surface-elevated p-4 text-center text-[0.85rem] text-ink-muted';

interface KpiCardProps {
  readonly kpiId: string;
  readonly label: string;
  readonly value: string | number;
  readonly sublabel: string;
  readonly accentBar: NonNullable<CardProps['accentBar']>;
  readonly icon: IconName;
  readonly iconClassName: string;
}

function KpiCard({ kpiId, label, value, sublabel, accentBar, icon, iconClassName }: KpiCardProps) {
  return (
    <Card
      variant="surface"
      size="sm"
      accentBar={accentBar}
      data-kpi={kpiId}
      className="overview-kpi-card gap-2.5 p-4 transition-[border-color] duration-200 ease-out hover:border-[var(--card-border-hover)] motion-reduce:transition-none"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="min-w-0 truncate font-[family-name:var(--font-mono)] text-[0.7rem] font-semibold uppercase tracking-[0.06em] text-ink-muted">
          {label}
        </span>
        <span
          className={cn(
            'inline-flex size-6 shrink-0 items-center justify-center rounded-[6px] border border-border bg-surface-elevated',
            iconClassName,
          )}
        >
          <Icon name={icon} size={13} />
        </span>
      </div>
      <div className="overview-kpi-value font-[family-name:var(--font-mono)] text-[1.75rem] font-bold leading-none text-ink tabular-nums">
        {value}
      </div>
      <div className="overview-kpi-sub truncate font-[family-name:var(--font-mono)] text-[0.72rem] text-ink-muted tabular-nums">
        {sublabel}
      </div>
    </Card>
  );
}

export const PermetKpiCard = memo(function PermetKpiCard() {
  const percent = useConsoleStore((s) => permetScore(s.status.cluster.data?.services ?? null).percent);
  const label = useConsoleStore((s) => permetScore(s.status.cluster.data?.services ?? null).label);
  const loaded = useConsoleStore((s) => s.status.cluster.data !== null);
  const failed = useConsoleStore((s) => s.status.cluster.data === null && s.status.cluster.error !== null);
  return (
    <KpiCard
      kpiId="permet-score"
      label="Permet Score"
      value={`${percent}%`}
      sublabel={loaded ? label : failed ? 'Unavailable' : 'Awaiting status'}
      accentBar="ok"
      icon="pulse"
      iconClassName="text-ok"
    />
  );
});

export const ActiveTurnsKpiCard = memo(function ActiveTurnsKpiCard() {
  const count = useConsoleStore((s) => tasksBadgeCount(s.status.cluster.data, s.selectedAgent));
  const loaded = useConsoleStore((s) => s.status.cluster.data !== null);
  return (
    <KpiCard
      kpiId="active-turns"
      label="Active Turns"
      value={count}
      sublabel={loaded ? (count === 0 ? 'Workers idle' : 'In flight / queued') : 'Loading...'}
      accentBar="info"
      icon="bolt"
      iconClassName="text-info"
    />
  );
});

export const ActiveBuildsKpiCard = memo(function ActiveBuildsKpiCard() {
  const count = useConsoleStore((s) => buildsBadgeCount(s.builds.list.data, s.selectedAgent));
  const loaded = useConsoleStore((s) => s.builds.list.data !== null);
  const failed = useConsoleStore((s) => s.builds.list.data === null && s.builds.list.error !== null);
  return (
    <KpiCard
      kpiId="active-builds"
      label="Active Builds"
      value={count}
      sublabel={loaded ? (count === 0 ? 'No active pipelines' : 'Running & queued') : failed ? 'Unavailable' : 'Loading...'}
      accentBar="warn"
      icon="wrench"
      iconClassName="text-warn"
    />
  );
});

export const ActiveSchedulesKpiCard = memo(function ActiveSchedulesKpiCard() {
  const count = useConsoleStore((s) => schedulesBadgeCount(s.schedules.list.data, s.selectedAgent));
  const loaded = useConsoleStore((s) => s.schedules.list.data !== null);
  const failed = useConsoleStore((s) => s.schedules.list.data === null && s.schedules.list.error !== null);
  return (
    <KpiCard
      kpiId="active-schedules"
      label="Active Schedules"
      value={count}
      sublabel={loaded ? (count === 0 ? 'No active routines' : 'Crons & one-shots') : failed ? 'Unavailable' : 'Loading...'}
      accentBar="accent"
      icon="alarm"
      iconClassName="text-accent"
    />
  );
});

interface UpcomingScheduleItem {
  readonly id: string;
  readonly title: string;
  readonly expr: string;
  readonly desc: string | undefined;
  readonly prompt: string;
  readonly nextAtMs: number;
}

function parseTimestampMs(raw: string | null | undefined): number {
  return raw ? Date.parse(raw) : Number.POSITIVE_INFINITY;
}

export const OverviewBuildsSection = memo(function OverviewBuildsSection() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const rawBuilds = useConsoleStore((s) => s.builds.list.data?.builds ?? EMPTY_BUILDS);
  const data = useConsoleStore((s) => s.builds.list.data);
  const listError = useConsoleStore((s) => s.builds.list.error);
  const detailData = useConsoleStore((s) => s.builds.detail.data);
  const builds = useMemo(() => filterByAgent(rawBuilds, selectedAgent), [rawBuilds, selectedAgent]);
  const activeCount = buildsBadgeCount(data, selectedAgent);
  const topBuilds = useMemo(
    () =>
      [...builds]
        .sort(compareBuilds)
        .slice(0, 3),
    [builds],
  );
  const panel = buildsPanelState(data !== null, topBuilds.length, listError);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [failed, setFailed] = useState<{ readonly id: string; readonly error: string } | null>(null);

  const targetBuild = useMemo(
    () => (expandedId ? topBuilds.find((b) => b.id === expandedId) : undefined),
    [topBuilds, expandedId],
  );
  const hasInlineChunks = Boolean(targetBuild?.chunks && targetBuild.chunks.length > 0);
  const hasDetailMatch = (detailData?.build?.id ?? detailData?.entry?.id) === expandedId;

  useEffect(() => {
    if (!expandedId || hasInlineChunks || hasDetailMatch) {
      return;
    }
    const controller = new AbortController();
    void syncBuildDetail(expandedId)(controller.signal).finally(() => {
      if (!controller.signal.aborted) {
        const latest = useConsoleStore.getState().builds.detail;
        if (latest.error) {
          setFailed({ id: expandedId, error: latest.error });
        }
      }
    });
    return () => {
      controller.abort();
    };
  }, [expandedId, hasInlineChunks, hasDetailMatch]);

  return (
    <Card
      variant="surface"
      className={cn(
        'hud-section bento-cell overview-bento-section',
        BENTO_CELL_CLASS,
      )}
      role="region"
      aria-label="Vanadis Build Pipeline Overview"
    >
      <div className={SECTION_HEADER_CLASS}>
        <div className={SECTION_TITLE_CLASS}>
          <span className="title-icon text-[1.1rem]">
            <Icon name="wrench" />
          </span>
          <h2 className={SECTION_HEADING_CLASS}>Vanadis Build Pipeline</h2>
        </div>
        <div className={SECTION_ACTIONS_CLASS}>
          <span id="overview-builds-badge" className="section-badge badge">
            {activeCount} ACTIVE
          </span>
          <Button variant="secondary" size="sm" className={EXPAND_BTN_CLASS} onClick={viewAllBuilds}>
            <span>Builds ↗</span>
          </Button>
        </div>
      </div>
      <div className="overview-bento-body flex flex-col gap-[0.6rem]">
        {panel === 'builds' && listError !== null ? (
          <div className={cn(OVERVIEW_ERROR_CLASS, 'overview-builds-stale')} role="alert">
            Unable to reach Vanadis — showing last snapshot: {listError}
          </div>
        ) : null}
        {panel === 'error' ? (
          <div className={OVERVIEW_ERROR_CLASS} role="alert">
            Unable to reach Vanadis: {listError}
          </div>
        ) : panel === 'loading' ? (
          <div className={OVERVIEW_LOADING_CLASS}>
            <span className="pulse-dot healthy" /> Loading builds...
          </div>
        ) : panel === 'idle' ? (
          <EmptyState
            variant="dashed"
            size="sm"
            description={<span className="text-[0.85rem] text-ink-muted">No active or queued builds</span>}
            className={OVERVIEW_IDLE_CLASS}
          />
        ) : (
          <Accordion.Root
            value={expandedId === null ? [] : [expandedId]}
            onValueChange={(next) => {
              setExpandedId(next[0] ?? null);
              setFailed(null);
            }}
            className="flex flex-col gap-[0.6rem] divide-y-0 rounded-none border-0 bg-transparent"
          >
            {topBuilds.map((build, i) => {
              const stats = computeBuildChunkStats(build);
              const badge = getBuildStatusBadgeInfo(build);
              const expanded = expandedId === build.id;
              const model = resolveBuildDetail(build.id, detailData, build);
              const resolvedChunks = model?.chunks ?? EMPTY_CHUNKS;
              const isBuildDetailMatch = (detailData?.build?.id ?? detailData?.entry?.id) === build.id;
              const isLoaded = (build.chunks?.length ?? 0) > 0 || isBuildDetailMatch;
              const hasFailed = !isLoaded && failed?.id === build.id;
              const isPending = !isLoaded && !hasFailed;

              return (
                <Accordion.Item
                  key={build.id}
                  value={build.id}
                  className={cn(
                    'overview-build-row box-border flex w-full cursor-default flex-col items-stretch rounded-[10px] border border-border bg-surface-elevated text-left font-[inherit] text-[0.85rem] text-ink transition-[background-color,border-color,box-shadow,transform] duration-200 ease-out hover:-translate-y-px hover:border-[var(--card-border-hover)] hover:bg-surface hover:shadow-[var(--ae-glass-highlight),0_4px_12px_rgb(0_0_0/0.12)] motion-reduce:transition-none motion-reduce:hover:translate-y-0',
                    i === 0 && 'dag-box border-l-[3px] border-l-[var(--accent-primary)]',
                    expanded && 'expanded border-[var(--accent-primary)] hover:border-[var(--accent-primary)]',
                  )}
                >
                  <Accordion.Header>
                    <Accordion.Trigger className="overview-build-header gap-2 rounded-[8px] px-4 py-3 font-[inherit] text-inherit hover:bg-transparent">
                      <div className="flex w-full min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
                        <div className="overview-row-left flex min-w-[140px] flex-1 items-center gap-2">
                          <span className="overview-row-title truncate font-[family-name:var(--font-heading)] text-[0.85rem] font-bold text-ink">
                            {build.title || `Build #${build.id}`}
                          </span>
                        </div>
                        <div className="overview-row-right flex min-w-0 shrink-0 flex-wrap items-center gap-2">
                          <Badge
                            tone={OVERVIEW_STATUS_TONE[badge.tone] ?? 'neutral'}
                            size="sm"
                            className={`overview-status-pill status-${badge.tone} ${cn(
                              'rounded-[4px] border px-[7px] py-0.5 font-[family-name:var(--font-mono)] text-[0.68rem] font-bold uppercase leading-normal tracking-[0.5px]',
                              OVERVIEW_STATUS_CLASS[badge.tone],
                            )}`}
                          >
                            {badge.label}
                          </Badge>
                          <span className="overview-chunk-progress whitespace-nowrap font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)] tabular-nums">
                            {stats.completed}/{stats.total} chunks
                          </span>
                        </div>
                      </div>
                    </Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel className="h-auto overflow-visible text-inherit transition-none">
                    <div className="overview-build-dag mt-1 w-full border-t border-dashed border-[var(--card-border)] pt-3">
                      {resolvedChunks.length > 0 ? (
                        <BuildDagGraph buildId={build.id} chunks={resolvedChunks} />
                      ) : isPending ? (
                        <div className={OVERVIEW_LOADING_CLASS}>
                          <span className="pulse-dot healthy" /> Loading build chunks...
                        </div>
                      ) : hasFailed ? (
                        <div className={OVERVIEW_ERROR_CLASS}>Failed to load build chunks: {failed.error}</div>
                      ) : (
                        <EmptyState
                          variant="dashed"
                          size="sm"
                          description={<span className="text-[0.8rem] text-ink-muted">No chunks registered</span>}
                          className={OVERVIEW_EMPTY_CLASS}
                        />
                      )}
                    </div>
                  </Accordion.Panel>
                </Accordion.Item>
              );
            })}
          </Accordion.Root>
        )}
      </div>
    </Card>
  );
});

export const OverviewSchedulesSection = memo(function OverviewSchedulesSection() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const rawCrons = useConsoleStore((s) => s.schedules.list.data?.crons ?? EMPTY_CRONS);
  const rawOneShots = useConsoleStore((s) => s.schedules.list.data?.one_shots ?? EMPTY_ONE_SHOTS);
  const summary = useConsoleStore((s) => s.schedules.list.data?.summary ?? null);
  const crons = useMemo(() => filterByAgent(rawCrons, selectedAgent), [rawCrons, selectedAgent]);
  const oneShots = useMemo(() => filterByAgent(rawOneShots, selectedAgent), [rawOneShots, selectedAgent]);
  const activeCount = useMemo(() => {
    if (selectedAgent === 'all') {
      return summary ? summary.total_active : crons.length + oneShots.length;
    }
    return crons.filter((c) => c.enabled).length + oneShots.length;
  }, [selectedAgent, summary, crons, oneShots]);

  const upcoming = useMemo<readonly UpcomingScheduleItem[]>(() => {
    const items: UpcomingScheduleItem[] = [];
    for (const cron of crons) {
      const desc = cron.cron_description || (cron as unknown as { description?: string }).description;
      items.push({
        id: cron.id,
        title: cron.title_prefix || 'Recurring Routine',
        expr: cron.timezone ? `${cron.cron_expr} (${cron.timezone})` : cron.cron_expr,
        desc,
        prompt: cron.prompt || 'No prompt configured',
        nextAtMs: parseTimestampMs(cron.next_run_at),
      });
    }
    for (const oneShot of oneShots) {
      items.push({
        id: oneShot.id,
        title: oneShot.prompt || 'One-Shot Reminder',
        expr: 'One-shot',
        desc: oneShot.run_at ? formatTimestamp(oneShot.run_at) : undefined,
        prompt: oneShot.prompt || 'No prompt configured',
        nextAtMs: parseTimestampMs(oneShot.run_at),
      });
    }
    items.sort((a, b) => a.nextAtMs - b.nextAtMs);
    return items.slice(0, 4);
  }, [crons, oneShots]);

  const [expandedId, setExpandedId] = useState<string | null>(null);

  return (
    <Card
      variant="surface"
      className={cn(
        'hud-section bento-cell overview-bento-section',
        BENTO_CELL_CLASS,
      )}
      role="region"
      aria-label="Upcoming Scheduled Routines Overview"
    >
      <div className={SECTION_HEADER_CLASS}>
        <div className={SECTION_TITLE_CLASS}>
          <span className="title-icon text-[1.1rem]">
            <Icon name="alarm" />
          </span>
          <h2 className={SECTION_HEADING_CLASS}>Upcoming Schedules</h2>
        </div>
        <div className={SECTION_ACTIONS_CLASS}>
          <span id="overview-schedules-badge" className="section-badge badge">
            {activeCount} ACTIVE
          </span>
          <Button variant="secondary" size="sm" className={EXPAND_BTN_CLASS} onClick={viewSchedules}>
            <span>Schedules ↗</span>
          </Button>
        </div>
      </div>
      <div className="overview-bento-body flex flex-col gap-[0.6rem]">
        {upcoming.length === 0 ? (
          <EmptyState
            variant="dashed"
            size="sm"
            description={<span className="text-[0.85rem] text-ink-muted">No upcoming schedules</span>}
            className={OVERVIEW_IDLE_CLASS}
          />
        ) : (
          <Accordion.Root
            value={expandedId === null ? [] : [expandedId]}
            onValueChange={(next) => setExpandedId(next[0] ?? null)}
            className="flex flex-col gap-[0.6rem] divide-y-0 rounded-none border-0 bg-transparent"
          >
            {upcoming.map((item) => {
              const expanded = expandedId === item.id;
              return (
                <Accordion.Item
                  key={item.id}
                  value={item.id}
                  className={cn(
                    'overview-schedule-row box-border flex w-full flex-col items-stretch rounded-[10px] border border-border bg-surface-elevated text-left font-[inherit] text-[0.85rem] text-ink transition-[background-color,border-color,box-shadow,transform] duration-200 ease-out hover:-translate-y-px hover:border-[var(--card-border-hover)] hover:bg-surface hover:shadow-[var(--ae-glass-highlight),0_4px_12px_rgb(0_0_0/0.12)] motion-reduce:transition-none motion-reduce:hover:translate-y-0',
                    expanded && 'expanded border-[var(--accent-primary)] hover:border-[var(--accent-primary)]',
                  )}
                >
                  <Accordion.Header>
                    <Accordion.Trigger className="overview-schedule-header gap-2 rounded-[8px] px-4 py-3 font-[inherit] text-inherit hover:bg-transparent">
                      <div className="flex w-full min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
                        <div className="overview-row-left flex min-w-[140px] flex-1 items-center gap-2">
                          <span className="overview-row-title truncate font-[family-name:var(--font-heading)] text-[0.85rem] font-bold text-ink">
                            {item.title}
                          </span>
                        </div>
                        <div className="overview-row-right flex min-w-0 shrink-0 flex-wrap items-center gap-2">
                          <span className="overview-cron-expr whitespace-nowrap rounded-[4px] border border-[rgb(var(--ae-info-rgb)/0.2)] bg-[rgb(var(--ae-info-rgb)/0.08)] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.75rem] text-[var(--accent-indigo)]">
                            {item.expr}
                          </span>
                          {item.desc ? (
                            <span className="overview-cron-desc max-w-[180px] truncate text-[0.75rem] text-[var(--text-dim)] max-md:hidden">
                              {item.desc}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    </Accordion.Trigger>
                  </Accordion.Header>
                  <Accordion.Panel className="h-auto overflow-visible text-inherit transition-none">
                    <div className="overview-schedule-prompt flex flex-col gap-[0.35rem] rounded-[6px] border border-[var(--card-border)] border-l-[3px] border-l-[var(--accent-primary)] bg-surface-elevated px-[0.85rem] py-[0.65rem]">
                      <span className="overview-schedule-prompt-label font-[family-name:var(--font-mono)] text-[0.65rem] font-bold tracking-[0.5px] text-[var(--text-dim)]">
                        PROMPT DIRECTIVE
                      </span>
                      <div className="overview-schedule-prompt-body break-words whitespace-pre-wrap font-[family-name:var(--font-mono)] text-[0.8rem] leading-[1.45] text-ink">
                        {item.prompt}
                      </div>
                    </div>
                  </Accordion.Panel>
                </Accordion.Item>
              );
            })}
          </Accordion.Root>
        )}
      </div>
    </Card>
  );
});

/**
 * The telemetry view (#telemetry-view). The view itself subscribes to nothing: every badge, list and card
 * selects its own slice of the status snapshot, so the shell of the view renders once.
 */
export default function TelemetryView() {
  return (
    <div className="overview-workspace mb-8 flex flex-col gap-4">
      <section
        className="overview-kpi-strip grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4"
        aria-label="System Metrics Summary"
      >
        <PermetKpiCard />
        <ActiveTurnsKpiCard />
        <ActiveBuildsKpiCard />
        <ActiveSchedulesKpiCard />
      </section>

      <div className="overview-bento-grid grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)]">
        <div className="overview-primary-col flex min-w-0 flex-col gap-4">
          <OverviewBuildsSection />

          <Card
            variant="surface"
            className={cn(
              'hud-section bento-cell services-grid-section',
              BENTO_CELL_CLASS,
            )}
          >
            <div className={SECTION_HEADER_CLASS}>
              <div className={SECTION_TITLE_CLASS}>
                <span className="title-icon text-[1.1rem]">
                  <Icon name="bolt" />
                </span>
                <h2 className={SECTION_HEADING_CLASS}>Cluster Service Matrix</h2>
              </div>
              <HealthyCount />
            </div>
            <ServicesGrid />
          </Card>

          <Card
            variant="surface"
            className={cn(
              'hud-section bento-cell deployment-pipeline-section',
              BENTO_CELL_CLASS,
            )}
          >
            <div className={SECTION_HEADER_CLASS}>
              <div className={SECTION_TITLE_CLASS}>
                <span className="title-icon text-[1.1rem]">
                  <Icon name="rocket" />
                </span>
                <h2 className={SECTION_HEADING_CLASS}>Deployment Pipeline</h2>
              </div>
              <div className="section-actions section-header-badges flex shrink-0 items-center gap-2">
                <DeployBadge />
              </div>
            </div>
            <Deployments />
          </Card>
        </div>

        <div className="overview-secondary-col flex min-w-0 flex-col gap-4">
          <Card
            variant="surface"
            className={cn(
              'hud-section bento-cell active-tasks-section',
              BENTO_CELL_CLASS,
            )}
            aria-live="polite"
          >
            <div className={SECTION_HEADER_CLASS}>
              <div className={SECTION_TITLE_CLASS}>
                <span className="title-icon text-[1.1rem]">
                  <Icon name="bolt" />
                </span>
                <h2 className={SECTION_HEADING_CLASS}>Active Agent Turns</h2>
              </div>
              <div className={SECTION_ACTIONS_CLASS}>
                <QueueBadge id="tasks-count-badge" />
                <Button variant="secondary" size="sm" className={EXPAND_BTN_CLASS} onClick={expandTasks}>
                  <span>Tasks ↗</span>
                </Button>
              </div>
            </div>
            <div className="active-tasks-container flex flex-col gap-4">
              <TaskQueue />
            </div>
          </Card>

          <OverviewSchedulesSection />
        </div>
      </div>
    </div>
  );
}
