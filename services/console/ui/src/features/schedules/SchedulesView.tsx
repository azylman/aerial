import { Badge, Banner, Button, Card, Heading, Icon, IconBadge, SearchInput, Separator, Skeleton, Text, Toggle, ToggleGroup, Tooltip } from '@aerial/ui';
import { memo, type RefObject, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { CronSchedule, OneShotSchedule, ScheduleRun, ScheduleSummaryMetrics } from '../../api/types';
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

const SUMMARY_CARD_CLASS = 'gap-0';
const SUMMARY_LABEL_CLASS = 'mb-2 block';
const SUMMARY_SUB_CLASS = 'mt-1.5 block';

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
  const rateTone = rate.className === 'text-ok' ? 'ok' : rate.className === 'text-warn' ? 'warn' : 'danger';
  return (
    <section
      aria-label="Schedule metrics"
      className="mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-sm:grid-cols-1"
    >
      <Card data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>ACTIVE CRONS</Text>{' '}
        <Text as="span" size="lg" weight="bold" tabular data-slot="metric-value" id="schedules-crons-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.cron_count ?? crons.length)
              : filterByAgent(crons, selectedAgent).length}
        </Text>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS} data-slot="metric-sub">RECURRING ROUTINES</Text>
      </Card>
      <Card data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>PENDING ONCE</Text>{' '}
        <Text as="span" size="lg" weight="bold" tabular data-slot="metric-value" id="schedules-oneshot-count">
          {summary === null
            ? '--'
            : selectedAgent === 'all'
              ? (summary.one_shot_count ?? oneShots.length)
              : filterByAgent(oneShots, selectedAgent).length}
        </Text>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS} data-slot="metric-sub">ONE-SHOT REMINDERS</Text>
      </Card>
      <Card data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>NEXT TRIGGER</Text>{' '}
        <span data-slot="metric-value"><NextTriggerValue target={next} /></span>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS} data-slot="metric-sub">UPCOMING RUN</Text>
      </Card>
      <Card data-slot="metric-card" className={SUMMARY_CARD_CLASS}>
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>24H SUCCESS RATE</Text>{' '}
        <Text
          as="span"
          size="lg"
          weight="bold"
          tone={rateTone}
          tabular
          data-slot="metric-value"
          id="schedules-success-rate"
        >
          {rate.text}
        </Text>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS} data-slot="metric-sub">{runsLoggedLabel(summary)}</Text>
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
      variant="segmented"
      size="sm"
      touchTarget
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as ScheduleFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="mb-2.5 flex max-w-full flex-wrap gap-2"
      aria-label="Schedule Category Filters"
    >
      {SCHEDULE_FILTERS.map((pill) => (
        <Toggle
          key={pill.id}
          value={pill.id}
          variant="segmented"
          size="sm"
          className="gap-1.5"
        >
          {pill.label}{' '}
          <Badge tone="neutral">
            {counts[pill.id]}
          </Badge>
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
    <Badge tone="neutral" data-slot="count-badge">
      {total} ACTIVE
    </Badge>
  );
});

function SchedulesSkeleton() {
  return [0, 1, 2, 3].map((i) => (
    <Card
      key={i}
      variant="recessed"
      className="fact-card-skeleton"
    >
      <div className="flex h-44 flex-col justify-between">
        <Skeleton variant="line" className="h-4 w-2/5" />
        <Skeleton variant="block" className="my-3 h-15 w-full" />
        <Skeleton variant="line" className="h-3.5 w-1/2" />
      </div>
    </Card>
  ));
}

function SchedulesError({ message, onRetry }: { readonly message: string; readonly onRetry: () => void }) {
  return (
    <Banner
      tone="danger"
      role="alert"
      icon={<Icon name="bolt" size={16} />}
      title="Unable to reach scheduler"
      action={
        <Button variant="secondary" size="sm" touchTarget onClick={onRetry}>
          <Icon name="bolt" size={14} /> Retry
        </Button>
      }
      className="col-span-full"
    >
      <p>{message}</p>
    </Banner>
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
      <Card
        variant="recessed"
        data-empty-state="true"
        className="col-span-full items-center justify-center gap-3"
      >
        <IconBadge tone="neutral" size="md">
          <Icon name="timer" size={18} />
        </IconBadge>
        <div className="max-w-md min-w-0 space-y-1">
          <Heading level={3} size="sm" align="center">
            No scheduled routines match your filters
          </Heading>
          <Text size="xs" tone="muted" align="center" className="mt-1.5">
            Try adjusting your keyword filter or switching category pills.
          </Text>
        </div>
      </Card>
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
      className="schedules-grid grid grid-cols-[repeat(auto-fill,minmax(min(350px,100%),1fr))] gap-5 max-lg:grid-cols-[repeat(auto-fill,minmax(min(280px,100%),1fr))] max-md:grid-cols-1"
      id="schedules-grid"
      aria-live="polite"
      aria-busy={phase === 'loading' ? true : undefined}
    >
      {phase === 'loading' ? <span className="sr-only">Loading schedules…</span> : null}
      {body}
    </div>
  );
});

const RunsList = memo(function RunsList({ runs }: { readonly runs: readonly ScheduleRun[] }) {
  const loaded = useConsoleStore(selectRunsLoaded);
  const shown = useFirstPassLimit(loaded ? runs.length : 0, FIRST_PASS_RUNS);
  return (
    <div className="runs-feed-container flex min-w-0 flex-col gap-3.5" id="runs-feed-container" aria-live="polite">
      {!loaded ? null : runs.length === 0 ? (
        <Card
          variant="recessed"
          data-empty-state="true"
          className="col-span-full items-center justify-center gap-3"
        >
          <IconBadge tone="neutral" size="md">
            <Icon name="clipboard" size={18} />
          </IconBadge>
          <div className="max-w-md min-w-0 space-y-1">
            <Heading level={3} size="sm" align="center">
              No recent execution runs
            </Heading>
            <Text size="xs" tone="muted" align="center" className="mt-1.5">
              Schedule execution history and outcome logs will appear here.
            </Text>
          </div>
        </Card>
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
      className="mb-3 flex-row flex-wrap items-center gap-3"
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
        className="min-w-[min(280px,100%)] flex-1"
      />
      <div className="toolbar-actions flex items-center gap-2">
        <Tooltip.Root>
          <Tooltip.Trigger
            render={
              <Button variant="secondary" size="sm" touchTarget onClick={onRefresh}>
                <Icon name="refresh" size={14} /> Sync
              </Button>
            }
          />
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup>Sync schedules</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </div>
    </Card>
  );
});

/** Static section heading; memoized so a re-render of the view leaves it alone. */
const SectionTitle = memo(function SectionTitle({
  id,
  icon,
  title,
}: {
  readonly id: string;
  readonly icon: 'alarm' | 'clipboard';
  readonly title: string;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <Icon name={icon} size={16} className="shrink-0" />
      <Heading id={id} level={2} size="lg" className="min-w-0 wrap-break-word">
        {title}
      </Heading>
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
        <Banner tone="warn" className="mb-6 items-center gap-3">
          <Text as="span" size="sm">Reconnecting — showing cached data</Text>
        </Banner>
      ) : null}

      <ScheduleMetrics />

      <SearchToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />

      <SchedulePills filter={filter} onSelect={setFilter} />

      <div className="mb-3 flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1 px-1">
        <Text as="span" size="xs" tone="muted" mono>
          {resultsLabel(
            phase === 'ready' || phase === 'stale',
            visibleCrons.length + visibleOneShots.length,
            crons.length + oneShots.length,
          )}
        </Text>
        <Text as="span" size="xs" tone="muted" mono>Press Esc to clear search</Text>
      </div>

      {showsGrid(filter) ? (
        <section className="schedules-grid-section mb-10" aria-labelledby="schedules-routines-heading">
          <div className="mb-2 flex min-w-0 flex-wrap items-center justify-between gap-2">
            <SectionTitle id="schedules-routines-heading" icon="alarm" title="Active Scheduled Routines" />
            <ActiveBadge />
          </div>
          <Separator className="mb-4" />
          <ScheduleGrid phase={phase} crons={visibleCrons} oneShots={visibleOneShots} onRetry={refresh} />
        </section>
      ) : null}

      {showsRuns(filter) ? (
        <section className="runs-feed-section mb-10" aria-labelledby="schedules-runs-heading">
          <div className="mb-2 flex min-w-0 flex-wrap items-center justify-between gap-2">
            <SectionTitle id="schedules-runs-heading" icon="clipboard" title="Execution Run Audit Log" />
            <Badge tone="neutral" data-slot="count-badge">
              {visibleRuns.length} RUNS
            </Badge>
          </div>
          <Separator className="mb-4" />
          <RunsList runs={visibleRuns} />
        </section>
      ) : null}
    </HighlightQuery>
  );
}
