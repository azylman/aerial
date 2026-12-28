import { Badge, Banner, Button, Card, cn, EmptyState, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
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
  'summary-card relative gap-0 overflow-hidden border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.85rem] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] transition-[border-color,box-shadow,transform] duration-300 hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] motion-reduce:transition-none motion-reduce:hover:translate-y-0';
const SUMMARY_LABEL_CLASS = 'label mb-2 block text-[0.7rem] font-bold tracking-[1px] text-ink-muted';
const SUMMARY_VALUE_CLASS =
  'value font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'sub-label mt-[0.4rem] block text-[0.7rem] text-[var(--text-dim)]';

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
  const rateTone = rate.className.includes('schedules-rate-amber')
    ? 'text-warn'
    : rate.className.includes('text-danger')
      ? 'text-danger'
      : 'text-ok';
  return (
    <section className="summary-bar mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2">
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>ACTIVE CRONS</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="schedules-crons-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.cron_count ?? crons.length)
              : filterByAgent(crons, selectedAgent).length}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>RECURRING ROUTINES</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>PENDING ONCE</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="schedules-oneshot-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.one_shot_count ?? oneShots.length)
              : filterByAgent(oneShots, selectedAgent).length}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>ONE-SHOT REMINDERS</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>NEXT TRIGGER</span> <NextTriggerValue target={next} />{' '}
        <span className={SUMMARY_SUB_CLASS}>UPCOMING RUN</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>24H SUCCESS RATE</span>{' '}
        <span
          className={`${rate.className} ${cn(
            'font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] tabular-nums',
            rateTone,
          )}`}
          id="schedules-success-rate"
        >
          {rate.text}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>{runsLoggedLabel(summary)}</span>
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
      className="category-pills-bar mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
      aria-label="Schedule Category Filters"
    >
      {SCHEDULE_FILTERS.map((pill) => (
        <Toggle
          key={pill.id}
          value={pill.id}
          variant="pill"
          size="sm"
          className={cn(
            'cat-pill h-auto min-h-0 cursor-pointer gap-[0.4rem] rounded-full border-[0.5px] px-[0.85rem] py-[0.4rem] font-[family-name:var(--font-mono)] text-[0.75rem] font-bold backdrop-blur-md transition-[background-color,border-color,color,box-shadow] duration-200 motion-reduce:transition-none',
            pill.id === filter
              ? 'active border-[var(--pill-active-bg)] bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_3px_rgba(20,20,19,0.12)] data-[pressed]:border-[var(--pill-active-bg)] data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
              : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted hover:border-[var(--card-border-hover)] hover:text-ink',
          )}
        >
          {pill.label}{' '}
          <span
            className={cn(
              'pill-count rounded-[10px] px-1.5 py-px text-[0.65rem] tabular-nums',
              pill.id === filter ? 'bg-white/20 text-[var(--pill-active-fg)]' : 'bg-[var(--ae-glass-inset)] text-inherit',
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
      className="section-badge rounded-[4px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 text-[0.75rem] font-bold leading-normal text-ink tabular-nums"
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
      className="fact-card-skeleton relative flex h-[180px] flex-col justify-between overflow-hidden rounded-xl border border-dashed border-[var(--card-border)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md"
    >
      <Skeleton variant="line" className="skeleton-box skeleton-title h-[18px] w-[40%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
      <Skeleton variant="block" className="skeleton-box skeleton-body my-3 h-[60px] w-full rounded-[4px] bg-[var(--ae-glass-inset)]" />
      <Skeleton variant="line" className="skeleton-box skeleton-meta h-[14px] w-[50%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
    </div>
  ));
}

function SchedulesError({ message, onRetry }: { readonly message: string; readonly onRetry: () => void }) {
  return (
    <div className="permet-alert-box col-span-full rounded-xl border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.06)] px-6 py-10 text-center shadow-[0_1px_4px_rgb(var(--ae-danger-rgb)/0.08)]">
      <h3 className="mb-2 font-[family-name:var(--font-heading)] text-[1.25rem] tracking-[0.5px] text-danger">
        <Glyph name="bolt" /> Unable to reach scheduler
      </h3>
      <p className="mb-6 text-[0.85rem] text-ink-muted">{message}</p>
      <Button
        variant="secondary"
        size="sm"
        className="cyber-btn-secondary mx-auto min-h-[36px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.55rem] font-[family-name:var(--font-mono)] text-[0.8rem] font-bold text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md hover:border-[var(--card-border-hover)] hover:bg-surface-elevated"
        onClick={onRetry}
      >
        <span className="refresh-icon inline-flex items-center">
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
        icon={<span className="empty-state-glyph mb-[0.6rem] inline-flex text-[1.6rem]"><Glyph name="timer" /></span>}
        title={<span className="empty-state-title font-bold text-ink">No scheduled routines match your filters</span>}
        description={
          <span className="empty-state-hint mt-1.5 block text-[0.75rem] text-[var(--text-dim)]">
            Try adjusting your keyword filter or switching category pills.
          </span>
        }
        className="empty-state-box col-span-full border-[var(--card-border)] px-6 py-12 text-ink-muted"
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
          icon={<span className="empty-state-glyph mb-[0.6rem] inline-flex text-[1.6rem]"><Glyph name="clipboard" /></span>}
          title={<span className="empty-state-title font-bold text-ink">No recent execution runs</span>}
          description={
            <span className="empty-state-hint mt-1.5 block text-[0.75rem] text-[var(--text-dim)]">
              Schedule execution history and outcome logs will appear here.
            </span>
          }
          className="empty-state-box col-span-full border-[var(--card-border)] px-6 py-12 text-ink-muted"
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
      variant="glass"
      size="sm"
      className="schedules-toolbar-card mb-3 flex-row flex-wrap items-center gap-3 border-[var(--card-border)] px-[0.85rem] py-[0.6rem]"
    >
      <div className="toolbar-search-wrap relative flex min-w-[min(280px,100%)] flex-1 items-center">
        <span className="search-icon pointer-events-none absolute left-4 inline-flex items-center text-[0.95rem] text-accent opacity-80">
          <Icon name="search" />
        </span>
        <input
          ref={inputRef}
          type="text"
          id="schedules-search-input"
          className="cyber-input"
          placeholder="Search schedules, prompts, or target IDs (press '/' to focus)..."
          aria-label="Search schedules"
          autoComplete="off"
          spellCheck={false}
          value={search}
          onChange={(e) => onSearch(e.target.value)}
        />
        {search ? (
          <button
            type="button"
            className="search-clear-btn absolute right-3 inline-flex cursor-pointer items-center border-none bg-transparent text-[1.3rem] leading-none text-ink-muted hover:text-accent"
            aria-label="Clear search"
            onClick={() => {
              onSearch('');
              inputRef.current?.focus();
            }}
          >
            <Icon name="x" size={18} />
          </button>
        ) : null}
      </div>
      <div className="toolbar-actions flex items-center gap-2">
        <Button
          variant="secondary"
          size="sm"
          className="cyber-btn-secondary min-h-[36px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.55rem] font-[family-name:var(--font-mono)] text-[0.8rem] font-bold text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md hover:border-[var(--card-border-hover)] hover:bg-surface-elevated"
          title="Sync schedules"
          onClick={onRefresh}
        >
          <span className="refresh-icon inline-flex items-center">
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
    <div className="section-title flex items-center gap-2.5">
      <span className="title-icon text-[1.1rem]">
        <Icon name={icon} />
      </span>
      <h2 className="font-[family-name:var(--font-heading)] text-[1.1rem] font-bold tracking-[0.5px] text-ink">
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
          className="reconnect-banner mb-6 items-center gap-3 rounded-lg border-[var(--accent-amber)] bg-[rgb(var(--ae-warn-rgb)/0.08)] px-5 py-[0.65rem] text-[0.78rem] font-bold tracking-[0.5px] text-warn shadow-[0_1px_3px_rgb(var(--ae-warn-rgb)/0.1)]"
        >
          <span className="reconnect-text">Reconnecting — showing cached data</span>
        </Banner>
      ) : null}

      <ScheduleMetrics />

      <SearchToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />

      <SchedulePills filter={filter} onSelect={setFilter} />

      <div className="results-telemetry-bar mb-3 flex items-center justify-between px-1 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)]">
        <span>
          {resultsLabel(
            phase === 'ready' || phase === 'stale',
            visibleCrons.length + visibleOneShots.length,
            crons.length + oneShots.length,
          )}
        </span>
        <span className="telemetry-hint opacity-70">Press Esc to clear search</span>
      </div>

      {showsGrid(filter) ? (
        <section className="schedules-grid-section mb-10">
          <div className="section-title-bar mb-4 flex items-center justify-between border-b-[0.5px] border-[var(--ae-glass-hairline)] pb-2">
            <SectionTitle icon="alarm" title="Active Scheduled Routines" />
            <ActiveBadge />
          </div>
          <ScheduleGrid phase={phase} crons={visibleCrons} oneShots={visibleOneShots} onRetry={refresh} />
        </section>
      ) : null}

      {showsRuns(filter) ? (
        <section className="runs-feed-section mb-10">
          <div className="section-title-bar mb-4 flex items-center justify-between border-b-[0.5px] border-[var(--ae-glass-hairline)] pb-2">
            <SectionTitle icon="clipboard" title="Execution Run Audit Log" />
            <Badge
              tone="neutral"
              size="sm"
              className="section-badge rounded-[4px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 text-[0.75rem] font-bold leading-normal text-ink tabular-nums"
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
