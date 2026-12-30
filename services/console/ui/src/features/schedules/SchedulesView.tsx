import { Badge, Banner, Button, Card, cn, EmptyState, SearchInput, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, type RefObject, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { CronSchedule, OneShotSchedule, ScheduleRun, ScheduleSummaryMetrics } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { Icon } from '../../components/Icon';
import { useFirstPassLimit } from '../../hooks/useFirstPassLimit';
import { useSearchShortcutTarget } from '../../hooks/useKeyboardShortcuts';
import { usePollingSync } from '../../hooks/usePollingSync';
import { useTabActive } from '../../hooks/useTabActive';
import { HighlightQuery } from '../../lib/search';
import { filterByAgent } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { NextTriggerValue } from './Countdown';
import { syncScheduleRuns, syncSchedules } from './data';
import {
  earliestTrigger,
  filterCrons,
  filterOneShots,
  filterRuns,
  normalizeQuery,
  resultsLabel,
  runsLoggedLabel,
  SCHEDULE_FILTERS,
  type ScheduleFilter,
  showsGrid,
  showsRuns,
  successRate,
} from './model';
import { RunCard } from './RunsFeed';
import { CronCard, OneShotCard } from './ScheduleCards';

/** Poll cadence for the schedules tab. */
export const SCHEDULES_POLL_MS = 10_000;

const EMPTY_CRONS: readonly CronSchedule[] = Object.freeze([]);
const EMPTY_ONE_SHOTS: readonly OneShotSchedule[] = Object.freeze([]);
const EMPTY_RUNS: readonly ScheduleRun[] = Object.freeze([]);

const selectCrons = (s: ConsoleState): readonly CronSchedule[] => s.schedules.list.data?.crons ?? EMPTY_CRONS;
const selectOneShots = (s: ConsoleState): readonly OneShotSchedule[] =>
  s.schedules.list.data?.one_shots ?? EMPTY_ONE_SHOTS;
const selectSummary = (s: ConsoleState): ScheduleSummaryMetrics | null => s.schedules.list.data?.summary ?? null;
const selectRuns = (s: ConsoleState): readonly ScheduleRun[] => s.schedules.runs.data?.runs ?? EMPTY_RUNS;
const selectRunsLoaded = (s: ConsoleState): boolean => s.schedules.runs.data !== null;
const selectListError = (s: ConsoleState): string | null => s.schedules.list.error;
const selectScheduleCount = (s: ConsoleState): number => selectCrons(s).length + selectOneShots(s).length;

const SUMMARY_CARD_CLASS =
  'gap-0 px-4 py-[0.85rem] transition-[border-color,box-shadow,transform] duration-300 hover:-translate-y-0.5 motion-reduce:transition-none motion-reduce:hover:translate-y-0';
const SUMMARY_LABEL_CLASS = 'mb-2 block text-[0.7rem] font-bold tracking-[1px] text-ink-muted';
const SUMMARY_VALUE_CLASS = 'font-sans text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'mt-[0.4rem] block text-[0.7rem] text-ink-muted';

/**
 * Lifecycle of the schedules list (fetchSchedules): skeleton until the first answer, the error
 * box when a poll fails with nothing cached, and the reconnect banner over a stale cached list.
 */
export type ListPhase = 'loading' | 'ready' | 'stale' | 'error';

export function listPhase(s: ConsoleState): ListPhase {
  const { data, error } = s.schedules.list;
  if (error === null) return data === null ? 'loading' : 'ready';
  return selectScheduleCount(s) > 0 ? 'stale' : 'error';
}

/** Polls both endpoints now (SYNC and RETRY buttons); a newer click or unmount cancels the last. */
function useManualSync(): () => void {
  const inflight = useRef<AbortController | null>(null);
  useEffect(() => () => inflight.current?.abort(), []);
  return useCallback(() => {
    inflight.current?.abort();
    const controller = new AbortController();
    inflight.current = controller;
    void syncSchedules(controller.signal);
    void syncScheduleRuns(controller.signal);
  }, []);
}

/** The four summary cards; subscribes to the summary and the schedule lists only. */
const ScheduleMetrics = memo(function ScheduleMetrics() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const summary = useConsoleStore(selectSummary);
  const crons = useConsoleStore(selectCrons);
  const oneShots = useConsoleStore(selectOneShots);
  const next = useMemo(() => earliestTrigger(crons, oneShots), [crons, oneShots]);
  const rate = successRate(summary);
  return (
    <section
      aria-label="Schedule metrics"
      className="mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2"
    >
      <Card size="sm" interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>ACTIVE CRONS</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} data-slot="metric-value" id="schedules-crons-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.cron_count ?? crons.length)
              : filterByAgent(crons, selectedAgent).length}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS} data-slot="metric-sub">RECURRING ROUTINES</span>
      </Card>
      <Card size="sm" interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>PENDING ONCE</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} data-slot="metric-value" id="schedules-oneshot-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.one_shot_count ?? oneShots.length)
              : filterByAgent(oneShots, selectedAgent).length}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS} data-slot="metric-sub">ONE-SHOT REMINDERS</span>
      </Card>
      <Card size="sm" interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>NEXT TRIGGER</span>{' '}
        <span data-slot="metric-value"><NextTriggerValue target={next} /></span>{' '}
        <span className={SUMMARY_SUB_CLASS} data-slot="metric-sub">UPCOMING RUN</span>
      </Card>
      <Card size="sm" interactive data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>24H SUCCESS RATE</span>{' '}
        <span
          className={cn(SUMMARY_VALUE_CLASS, rate.className)}
          data-slot="metric-value"
          id="schedules-success-rate"
        >
          {rate.text}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS} data-slot="metric-sub">{runsLoggedLabel(summary)}</span>
      </Card>
    </section>
  );
});

interface PillsProps {
  readonly filter: ScheduleFilter;
  readonly onSelect: (filter: ScheduleFilter) => void;
}

/** Category pills with their counts. */
const SchedulePills = memo(function SchedulePills({ filter, onSelect }: PillsProps) {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const rawCrons = useConsoleStore(selectCrons);
  const rawOneShots = useConsoleStore(selectOneShots);
  const rawRuns = useConsoleStore(selectRuns);
  const totalRuns = useConsoleStore((s) => s.schedules.runs.data?.total || 0);

  const counts: Readonly<Record<ScheduleFilter, number>> = useMemo(() => {
    const crons = filterByAgent(rawCrons, selectedAgent).length;
    const oneShots = filterByAgent(rawOneShots, selectedAgent).length;
    const runs = selectedAgent === 'all' ? (totalRuns || rawRuns.length) : filterByAgent(rawRuns, selectedAgent).length;
    return {
      ALL: crons + oneShots,
      CRON: crons,
      ONE_SHOT: oneShots,
      RUNS: runs,
    };
  }, [rawCrons, rawOneShots, rawRuns, totalRuns, selectedAgent]);

  const groupValue = useMemo(() => [filter], [filter]);

  return (
    <ToggleGroup
      variant="pill"
      size="sm"
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as ScheduleFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
      aria-label="Schedule Category Filters"
    >
      {SCHEDULE_FILTERS.map((pill) => (
        <Toggle
          key={pill.id}
          value={pill.id}
          variant="pill"
          size="sm"
          className="h-auto min-h-0 gap-[0.4rem] px-[0.85rem] py-[0.4rem] font-mono text-[0.75rem] font-bold"
        >
          {pill.label}{' '}
          <span
            className={cn(
              'rounded-[10px] px-1.5 py-px text-[0.65rem] tabular-nums',
              pill.id === filter ? 'bg-white/20 text-inherit' : 'bg-glass-inset text-inherit',
            )}
          >
            {counts[pill.id]}
          </span>
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

const ActiveBadge = memo(function ActiveBadge() {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const summary = useConsoleStore(selectSummary);
  const rawCrons = useConsoleStore(selectCrons);
  const rawOneShots = useConsoleStore(selectOneShots);
  const total = useMemo(() => {
    if (selectedAgent === 'all') return summary?.total_active ?? 0;
    return (
      filterByAgent(rawCrons, selectedAgent).filter((c) => c.enabled).length +
      filterByAgent(rawOneShots, selectedAgent).length
    );
  }, [summary, rawCrons, rawOneShots, selectedAgent]);
  return (
    <Badge
      tone="neutral"
      size="sm"
      data-slot="count-badge"
      className="px-2.5 py-1 text-[0.75rem] font-bold leading-normal tabular-nums"
    >
      {total} ACTIVE
    </Badge>
  );
});

function SchedulesSkeleton() {
  return [0, 1, 2, 3].map((i) => (
    <div
      key={i}
      aria-busy="true"
      className="fact-card-skeleton relative flex h-[180px] flex-col justify-between overflow-hidden rounded-xl border border-dashed border-glass-hairline bg-glass-card p-5 backdrop-blur-md after:absolute after:inset-0 after:-translate-x-full after:bg-[linear-gradient(90deg,transparent,rgb(var(--ae-ink-rgb)/0.06),transparent)] after:content-['']"
    >
      <Skeleton variant="line" className="h-[18px] w-[40%] rounded-[4px] bg-glass-inset" />
      <Skeleton variant="block" className="my-3 h-[60px] w-full rounded-[4px] bg-glass-inset" />
      <Skeleton variant="line" className="h-[14px] w-[50%] rounded-[4px] bg-glass-inset" />
    </div>
  ));
}

function SchedulesError({ message, onRetry }: { readonly message: string; readonly onRetry: () => void }) {
  return (
    <div
      role="alert"
      className="col-span-full rounded-xl border border-danger bg-danger-soft px-6 py-10 text-center shadow-[0_1px_4px_rgb(var(--ae-danger-rgb)/0.08)]"
    >
      <h3 className="mb-2 font-sans text-[1.25rem] tracking-[0.5px] text-danger">
        <Glyph name="bolt" /> Unable to reach scheduler
      </h3>
      <p className="mb-6 text-[0.85rem] text-ink-muted">{message}</p>
      <Button
        variant="secondary"
        size="sm"
        className="mx-auto min-h-[36px] px-4 py-[0.55rem] font-mono text-[0.8rem] font-bold"
        onClick={onRetry}
      >
        <span className="inline-flex items-center">
          <Icon name="bolt" />
        </span>{' '}
        Retry
      </Button>
    </div>
  );
}

interface GridProps {
  readonly phase: ListPhase;
  readonly crons: readonly CronSchedule[];
  readonly oneShots: readonly OneShotSchedule[];
  readonly onRetry: () => void;
}

/** About one screen of schedule cards, counted across crons then one-shots; the rest follow the first paint. */
const FIRST_PASS_SCHEDULES = 12;
/** About one screen of run cards; the rest follow the first paint. */
const FIRST_PASS_RUNS = 10;

const ScheduleGrid = memo(function ScheduleGrid({ phase, crons, oneShots, onRetry }: GridProps) {
  const error = useConsoleStore(selectListError);
  const listed = phase === 'loading' || phase === 'error' ? 0 : crons.length + oneShots.length;
  const shown = useFirstPassLimit(listed, FIRST_PASS_SCHEDULES);
  const shownCrons = Math.min(crons.length, shown);
  let body;
  if (phase === 'loading') body = <SchedulesSkeleton />;
  else if (phase === 'error') body = <SchedulesError message={error ?? ''} onRetry={onRetry} />;
  else if (crons.length + oneShots.length === 0) {
    body = (
      <EmptyState
        variant="dashed"
        size="md"
        icon={<span className="mb-[0.6rem] inline-flex text-[1.6rem]"><Glyph name="timer" /></span>}
        title={<span className="font-bold text-ink">No scheduled routines match your filters</span>}
        description={
          <span className="mt-1.5 block text-[0.75rem] text-ink-muted">
            Try adjusting your keyword filter or switching category pills.
          </span>
        }
        className="col-span-full px-6 py-12 text-ink-muted"
      />
    );
  } else {
    body = (
      <>
        {crons.slice(0, shownCrons).map((cron) => (
          <CronCard key={cron.id} cron={cron} />
        ))}
        {oneShots.slice(0, shown - shownCrons).map((oneShot) => (
          <OneShotCard key={oneShot.id} oneShot={oneShot} />
        ))}
      </>
    );
  }
  return (
    <div
      className="schedules-grid grid grid-cols-[repeat(auto-fill,minmax(350px,1fr))] gap-5 max-lg:grid-cols-[repeat(auto-fill,minmax(280px,1fr))] max-md:grid-cols-1"
      id="schedules-grid"
      aria-live="polite"
    >
      {body}
    </div>
  );
});

const RunsList = memo(function RunsList({ runs }: { readonly runs: readonly ScheduleRun[] }) {
  const loaded = useConsoleStore(selectRunsLoaded);
  const shown = useFirstPassLimit(loaded ? runs.length : 0, FIRST_PASS_RUNS);
  return (
    <div className="runs-feed-container flex flex-col gap-[0.85rem]" id="runs-feed-container" aria-live="polite">
      {!loaded ? null : runs.length === 0 ? (
        <EmptyState
          variant="dashed"
          size="md"
          icon={<span className="mb-[0.6rem] inline-flex text-[1.6rem]"><Glyph name="clipboard" /></span>}
          title={<span className="font-bold text-ink">No recent execution runs</span>}
          description={
            <span className="mt-1.5 block text-[0.75rem] text-ink-muted">
              Schedule execution history and outcome logs will appear here.
            </span>
          }
          className="col-span-full px-6 py-12 text-ink-muted"
        />
      ) : (
        runs.slice(0, shown).map((run) => <RunCard key={run.id} run={run} />)
      )}
    </div>
  );
});

interface ToolbarProps {
  readonly search: string;
  readonly onSearch: (value: string) => void;
  readonly onRefresh: () => void;
  readonly inputRef: RefObject<HTMLInputElement | null>;
}

/** Search box, clear and sync buttons; memoized so polls never re-render it. */
const SearchToolbar = memo(function SearchToolbar({ search, onSearch, onRefresh, inputRef }: ToolbarProps) {
  return (
    <Card
      size="sm"
      className="schedules-toolbar-card mb-3 flex-row flex-wrap items-center gap-3 px-[0.85rem] py-[0.6rem]"
    >
      <SearchInput
        ref={inputRef}
        id="schedules-search-input"
        size="md"
        shortcut="/"
        placeholder="Search schedules, prompts, or target IDs (press '/' to focus)..."
        aria-label="Search schedules"
        autoComplete="off"
        spellCheck={false}
        value={search}
        onValueChange={onSearch}
        onClear={() => {
          onSearch('');
          inputRef.current?.focus();
        }}
        className="min-w-[min(280px,100%)] flex-1 border-glass-hairline bg-glass-inset"
      />
      <div className="toolbar-actions flex items-center gap-2">
        <Button
          variant="secondary"
          size="sm"
          className="min-h-[36px] px-4 py-[0.55rem] font-mono text-[0.8rem] font-bold"
          title="Sync schedules"
          onClick={onRefresh}
        >
          <span className="inline-flex items-center">
            <Icon name="refresh" />
          </span>{' '}
          Sync
        </Button>
      </div>
    </Card>
  );
});

/** Static section heading; memoized so a re-render of the view leaves it alone. */
const SectionTitle = memo(function SectionTitle({
  icon,
  title,
}: {
  readonly icon: 'alarm' | 'clipboard';
  readonly title: string;
}) {
  return (
    <div className="flex items-center gap-2.5">
      <span className="text-[1.1rem]">
        <Icon name={icon} />
      </span>
      <h2 className="font-sans text-[1.1rem] font-bold tracking-[0.5px] text-ink">
        {title}
      </h2>
    </div>
  );
});

/**
 * The schedules view (#schedules-view). Pill and search are local state and a keystroke filters and paints in
 * the same frame as the input. That stays cheap because cards are memoized per schedule (keyed by
 * id, so a card that stays visible keeps its DOM) and take no query prop: the query reaches only
 * their highlight leaves through HighlightQuery, and matching runs against cached haystacks. A
 * deferred query would cost a second render and frame per keystroke, which measured slower than
 * the render it defers. Countdowns are 1s-clock leaves.
 */
export default function SchedulesView() {
  const tabActive = useTabActive();
  usePollingSync(syncSchedules, SCHEDULES_POLL_MS, tabActive);
  usePollingSync(syncScheduleRuns, SCHEDULES_POLL_MS, tabActive);
  const refresh = useManualSync();

  const [filter, setFilter] = useState<ScheduleFilter>('ALL');
  const [search, setSearch] = useState('');
  const query = normalizeQuery(search);
  const inputRef = useRef<HTMLInputElement>(null);
  const clearSearch = useCallback(() => setSearch(''), []);
  useSearchShortcutTarget('schedules', inputRef, clearSearch);

  const phase = useConsoleStore(listPhase);
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const rawCrons = useConsoleStore(selectCrons);
  const rawOneShots = useConsoleStore(selectOneShots);
  const rawRuns = useConsoleStore(selectRuns);
  const crons = useMemo(() => filterByAgent(rawCrons, selectedAgent), [rawCrons, selectedAgent]);
  const oneShots = useMemo(() => filterByAgent(rawOneShots, selectedAgent), [rawOneShots, selectedAgent]);
  const runs = useMemo(() => filterByAgent(rawRuns, selectedAgent), [rawRuns, selectedAgent]);
  const visibleCrons = useMemo(() => filterCrons(crons, filter, query), [crons, filter, query]);
  const visibleOneShots = useMemo(() => filterOneShots(oneShots, filter, query), [oneShots, filter, query]);
  const visibleRuns = useMemo(() => filterRuns(runs, query), [runs, query]);

  return (
    <HighlightQuery value={query}>
      {phase === 'stale' ? (
        <Banner
          tone="warn"
          size="sm"
          className="mb-6 items-center gap-3 rounded-lg px-5 py-[0.65rem] text-[0.78rem] font-bold tracking-[0.5px]"
        >
          <span>Reconnecting — showing cached data</span>
        </Banner>
      ) : null}

      <ScheduleMetrics />

      <SearchToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />

      <SchedulePills filter={filter} onSelect={setFilter} />

      <div className="mb-3 flex items-center justify-between px-1 font-mono text-[0.72rem] text-ink-muted">
        <span>
          {resultsLabel(
            phase === 'ready' || phase === 'stale',
            visibleCrons.length + visibleOneShots.length,
            crons.length + oneShots.length,
          )}
        </span>
        <span className="opacity-70">Press Esc to clear search</span>
      </div>

      {showsGrid(filter) ? (
        <section className="schedules-grid-section mb-10">
          <div className="mb-4 flex items-center justify-between border-b-[0.5px] border-glass-hairline pb-2">
            <SectionTitle icon="alarm" title="Active Scheduled Routines" />
            <ActiveBadge />
          </div>
          <ScheduleGrid phase={phase} crons={visibleCrons} oneShots={visibleOneShots} onRetry={refresh} />
        </section>
      ) : null}

      {showsRuns(filter) ? (
        <section className="runs-feed-section mb-10">
          <div className="mb-4 flex items-center justify-between border-b-[0.5px] border-glass-hairline pb-2">
            <SectionTitle icon="clipboard" title="Execution Run Audit Log" />
            <Badge
              tone="neutral"
              size="sm"
              data-slot="count-badge"
              className="px-2.5 py-1 text-[0.75rem] font-bold leading-normal tabular-nums"
            >
              {visibleRuns.length} RUNS
            </Badge>
          </div>
          <RunsList runs={visibleRuns} />
        </section>
      ) : null}
    </HighlightQuery>
  );
}
