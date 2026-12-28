import { Banner, Button, Card, cn, EmptyState, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, type RefObject, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { BuildsAPIResponse, VanadisBuildDTO } from '../../api/types';
import { Icon } from '../../components/Icon';
import { useFirstPassLimit } from '../../hooks/useFirstPassLimit';
import { useSearchShortcutTarget } from '../../hooks/useKeyboardShortcuts';
import { usePollingSync } from '../../hooks/usePollingSync';
import { useTabActive } from '../../hooks/useTabActive';
import { buildsPanelState } from '../../lib/builds';
import { filterByAgent } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { BuildCard } from './BuildCard';
import { syncBuilds } from './data';
import {
  BUILD_FILTERS,
  type BuildFilter,
  chunkProgress,
  filterBuilds,
  type IndexedBuild,
  indexBuilds,
  normalizeQuery,
  pillCounts,
  resultsLabel,
  showsReconnect,
} from './model';

// The drawer body ships in this chunk; App lazy-loads it from here.
export { BuildDetailPanel } from './BuildDetail';

/** Poll cadence for the build queue tab. */
export const BUILDS_POLL_MS = 5000;

const EMPTY_BUILDS: readonly VanadisBuildDTO[] = Object.freeze([]);

const selectData = (s: ConsoleState): BuildsAPIResponse | null => s.builds.list.data;
const selectBuilds = (s: ConsoleState): readonly VanadisBuildDTO[] => s.builds.list.data?.builds ?? EMPTY_BUILDS;
const selectLoaded = (s: ConsoleState): boolean => s.builds.list.data !== null;
const selectListError = (s: ConsoleState): string | null => s.builds.list.error;
const selectReconnect = (s: ConsoleState): boolean => showsReconnect(s.builds.list.data, s.builds.list.error);

/** Polls the queue now (SYNC BUILDS); a newer click or unmount cancels the previous one. */
function useManualSync(): () => void {
  const inflight = useRef<AbortController | null>(null);
  useEffect(() => () => inflight.current?.abort(), []);
  return useCallback(() => {
    inflight.current?.abort();
    const controller = new AbortController();
    inflight.current = controller;
    void syncBuilds(controller.signal);
  }, []);
}

const ReconnectBanner = memo(function ReconnectBanner() {
  const show = useConsoleStore(selectReconnect);
  if (!show) return null;
  return (
    <Banner
      tone="warn"
      size="sm"
      className="reconnect-banner mb-6 items-center gap-3 rounded-lg border-[var(--accent-amber)] bg-[rgb(var(--ae-warn-rgb)/0.08)] px-5 py-[0.65rem] text-[0.78rem] font-bold tracking-[0.5px] text-warn shadow-[0_1px_3px_rgb(var(--ae-warn-rgb)/0.1)]"
    >
      <span className="reconnect-text">Reconnecting — showing cached data</span>
    </Banner>
  );
});

function MetricCard({ label, value, sub, id, className = 'value' }: {
  readonly label: string;
  readonly value: string | number;
  readonly sub: string;
  readonly id: string;
  readonly className?: string;
}) {
  return (
    <Card
      variant="glass"
      size="sm"
      className="summary-card relative gap-0 overflow-hidden border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.85rem] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] transition-[border-color,box-shadow,transform] duration-300 hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] motion-reduce:transition-none motion-reduce:hover:translate-y-0"
    >
      <div className="card-glow" />
      <span className="label mb-2 block text-[0.7rem] font-bold tracking-[1px] text-ink-muted">{label}</span>{' '}
      <span
        className={`${className} ${cn(
          'font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] tabular-nums',
          className.includes('text-success') ? 'text-ok' : 'text-ink',
        )}`}
        id={id}
      >
        {value}
      </span>{' '}
      <span className="sub-label mt-[0.4rem] block text-[0.7rem] text-[var(--text-dim)]">{sub}</span>
    </Card>
  );
}

/** The four summary cards (updateBuildsMetrics). */
const BuildsMetrics = memo(function BuildsMetrics({ index }: { readonly index: readonly IndexedBuild[] }) {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const data = useConsoleStore(selectData);
  const running = useMemo(() => {
    if (selectedAgent === 'all') return data?.running_count ?? 0;
    return index.filter((b) => b.state === 'running').length;
  }, [data, index, selectedAgent]);
  const queued = useMemo(() => {
    if (selectedAgent === 'all') return data?.queued_count ?? 0;
    return index.filter((b) => b.state === 'queued').length;
  }, [data, index, selectedAgent]);
  const completed = useMemo(() => {
    if (selectedAgent === 'all') return data?.completed_count ?? 0;
    return index.filter((b) => b.state === 'completed').length;
  }, [data, index, selectedAgent]);
  return (
    <section className="summary-bar mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2">
      <MetricCard label="RUNNING BUILDS" value={running} sub="ACTIVE PIPELINES" id="builds-running-count" />
      <MetricCard label="QUEUED BUILDS" value={queued} sub="PENDING DISPATCH" id="builds-queued-count" />
      <MetricCard label="COMPLETED BUILDS" value={completed} sub="FINISHED RUNS" id="builds-completed-count" />
      <MetricCard
        label="CHUNK PROGRESS"
        value={chunkProgress(index)}
        sub="COMPLETED / TOTAL"
        id="builds-chunks-progress"
        className="value text-success"
      />
    </section>
  );
});

interface ToolbarProps {
  readonly search: string;
  readonly onSearch: (value: string) => void;
  readonly onRefresh: () => void;
  readonly inputRef: RefObject<HTMLInputElement | null>;
}

/** Search box, clear and sync buttons; memoized so polls never re-render it. */
const BuildsToolbar = memo(function BuildsToolbar({ search, onSearch, onRefresh, inputRef }: ToolbarProps) {
  return (
    <Card
      variant="surface"
      size="sm"
      className="builds-toolbar-card mb-3 flex-row flex-wrap items-center justify-between gap-3 border-[var(--card-border)] px-[0.85rem] py-[0.6rem]"
    >
      <div className="toolbar-search-wrap relative flex min-w-[min(280px,100%)] flex-1 items-center">
        <span className="search-icon pointer-events-none absolute left-4 inline-flex items-center text-[0.95rem] text-accent opacity-80">
          <Icon name="search" />
        </span>
        <input
          ref={inputRef}
          type="text"
          id="builds-search-input"
          className="cyber-input"
          placeholder="Search builds, repos, or objectives (press '/' to focus)..."
          aria-label="Search builds"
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
          title="Sync builds from Vanadis"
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

interface PillsProps {
  readonly index: readonly IndexedBuild[];
  readonly filter: BuildFilter;
  readonly onSelect: (filter: BuildFilter) => void;
}

/** Queue-state pills with their counts. */
const BuildsPills = memo(function BuildsPills({ index, filter, onSelect }: PillsProps) {
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const data = useConsoleStore(selectData);
  const counts = useMemo(() => {
    if (selectedAgent === 'all') return pillCounts(data, index);
    const c: Record<BuildFilter, number> = { ALL: index.length, RUNNING: 0, QUEUED: 0, COMPLETED: 0 };
    for (const b of index) {
      if (b.state === 'running') c.RUNNING++;
      else if (b.state === 'queued') c.QUEUED++;
      else if (b.state === 'completed') c.COMPLETED++;
    }
    return c;
  }, [data, index, selectedAgent]);
  const groupValue = useMemo(() => [filter], [filter]);
  return (
    <ToggleGroup
      variant="pill"
      size="sm"
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as BuildFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="category-pills-bar mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
      aria-label="Build Queue Filter Pills"
    >
      {BUILD_FILTERS.map((pill) => (
        <Toggle
          key={pill}
          value={pill}
          variant="pill"
          size="sm"
          className={cn(
            'cat-pill h-auto min-h-0 cursor-pointer gap-[0.4rem] rounded-full border-[0.5px] px-[0.85rem] py-[0.4rem] font-[family-name:var(--font-mono)] text-[0.75rem] font-bold backdrop-blur-md transition-[background-color,border-color,color,box-shadow] duration-200 motion-reduce:transition-none',
            pill === filter
              ? 'active border-[var(--pill-active-bg)] bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_3px_rgba(20,20,19,0.12)] data-[pressed]:border-[var(--pill-active-bg)] data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
              : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted hover:border-[var(--card-border-hover)] hover:text-ink',
          )}
        >
          {pill}{' '}
          <span
            className={cn(
              'pill-count rounded-[10px] px-1.5 py-px text-[0.65rem] tabular-nums',
              pill === filter ? 'bg-white/20 text-[var(--pill-active-fg)]' : 'bg-[var(--ae-glass-inset)] text-inherit',
            )}
          >
            {counts[pill]}
          </span>
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

function BuildsSkeleton() {
  return [0, 1, 2, 3].map((i) => (
    <div
      key={i}
      aria-busy="true"
      className="fact-card-skeleton relative flex h-[180px] flex-col justify-between overflow-hidden rounded-xl border border-dashed border-[var(--card-border)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md"
    >
      <Skeleton variant="line" className="skeleton-box skeleton-build-title h-[18px] w-[40%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
      <Skeleton variant="block" className="skeleton-box skeleton-build-body my-3 h-[60px] w-full rounded-[4px] bg-[var(--ae-glass-inset)]" />
      <Skeleton variant="line" className="skeleton-box skeleton-build-meta h-[14px] w-[50%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
    </div>
  ));
}

function BuildsUnavailable({ error }: { readonly error: string }) {
  return (
    <Card
      variant="glass"
      size="sm"
      className="task-idle-card builds-error-card flex-row items-center justify-between border-dashed border-[var(--card-border)] p-6 text-[0.85rem] tracking-[0.5px] text-ink-muted max-md:flex-col max-md:items-start max-md:gap-2"
      role="alert"
    >
      <div className="idle-indicator flex items-center gap-2.5 text-ok">
        <span className="pulse-dot unhealthy" /> <span>Unable to reach Vanadis</span>
      </div>
      <div>Error: {error}</div>
    </Card>
  );
}

function NoBuilds() {
  return (
    <EmptyState
      variant="dashed"
      layout="horizontal"
      size="md"
      icon={<span className="pulse-dot healthy" />}
      title={<span className="font-normal text-ok">No builds match your filters</span>}
      action={<div className="text-ink-muted">No active or queued builds</div>}
      className="task-idle-card builds-empty-card col-span-full border-[var(--card-border)] p-6 text-[0.85rem] tracking-[0.5px] text-ink-muted max-md:flex-col max-md:items-start max-md:gap-2"
    />
  );
}

/** About one screen of build cards; the rest arrive right after the first paint. */
const FIRST_PASS_BUILDS = 10;

/**
 * The card grid: skeleton until the first payload, then cards (memoized per build) or the empty
 * row. The first pass with builds renders about one screen of cards and fills in after it paints.
 */
const BuildGrid = memo(function BuildGrid({ builds }: { readonly builds: readonly IndexedBuild[] }) {
  const loaded = useConsoleStore(selectLoaded);
  const error = useConsoleStore(selectListError);
  const shown = useFirstPassLimit(loaded ? builds.length : 0, FIRST_PASS_BUILDS);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const onToggle = useCallback((id: string) => {
    setExpandedId((prev) => (prev === id ? null : id));
  }, []);
  const panel = buildsPanelState(loaded, builds.length, error);
  let body;
  if (panel === 'loading') body = <BuildsSkeleton />;
  else if (panel === 'error') body = <BuildsUnavailable error={error ?? ''} />;
  else if (panel === 'idle') body = <NoBuilds />;
  else
    body = builds
      .slice(0, shown)
      .map((b) => <BuildCard key={b.build.id} build={b.build} expanded={expandedId === b.build.id} onToggle={onToggle} />);
  return (
    <div className="builds-grid grid grid-cols-1 gap-5" id="builds-grid" aria-live="polite">
      {body}
    </div>
  );
});

/**
 * The build queue view (#builds-view). Pill and search are local state; the visible cards derive from the
 * deferred search text, so a keystroke paints the input at once and the grid follows as a
 * background render. Builds are indexed once per (reconciled) object and cards are memoized per
 * build, so an unchanged poll renders nothing and a changed build re-renders only its own card.
 */
export default function BuildsView() {
  usePollingSync(syncBuilds, BUILDS_POLL_MS, useTabActive());
  const refresh = useManualSync();

  const [filter, setFilter] = useState<BuildFilter>('ALL');
  const [search, setSearch] = useState('');
  const query = normalizeQuery(useDeferredValue(search));
  const inputRef = useRef<HTMLInputElement>(null);
  const clearSearch = useCallback(() => setSearch(''), []);
  useSearchShortcutTarget('builds', inputRef, clearSearch);

  const rawBuilds = useConsoleStore(selectBuilds);
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const builds = useMemo(() => filterByAgent(rawBuilds, selectedAgent), [rawBuilds, selectedAgent]);
  const index = useMemo(() => indexBuilds(builds), [builds]);
  const visible = useMemo(() => filterBuilds(index, filter, query), [index, filter, query]);

  return (
    <>
      <ReconnectBanner />

      <BuildsMetrics index={index} />

      <BuildsToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />

      <BuildsPills index={index} filter={filter} onSelect={setFilter} />

      <div className="results-telemetry-bar mb-3 flex items-center justify-between px-1 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)]">
        <span id="builds-results-count">{resultsLabel(visible.length, index.length)}</span>
        <span className="telemetry-hint opacity-70">Press Esc to clear search</span>
      </div>

      <section className="builds-grid-section mb-10">
        <BuildGrid builds={visible} />
      </section>
    </>
  );
}
