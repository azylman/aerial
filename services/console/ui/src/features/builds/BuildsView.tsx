import { Badge, Banner, Card, Icon, Kbd, SearchInput, Skeleton, StatusDot, Text, Toggle, ToggleGroup, Toolbar, Tooltip } from '@aerial/ui';
import { memo, type RefObject, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { BuildsAPIResponse, VanadisBuildDTO } from '../../api/types';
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
    <Banner tone="warn" role="status" className="mb-6 min-w-0">
      <Text as="span" size="sm">Reconnecting — showing cached data</Text>
    </Banner>
  );
});

function MetricCard({ label, value, sub, id, tone = 'default' }: {
  readonly label: string;
  readonly value: string | number;
  readonly sub: string;
  readonly id: string;
  readonly tone?: 'default' | 'ok';
}) {
  return (
    <Card className="min-w-0 gap-0">
      <Text as="span" size="xs" tone="muted" weight="bold" uppercase className="mb-2 block break-words">{label}</Text>{' '}
      <Text as="span" size="lg" tone={tone === 'ok' ? 'ok' : 'default'} weight="bold" tabular id={id}>
        {value}
      </Text>{' '}
      <Text as="span" size="xs" tone="muted" className="mt-1.5 block break-words">{sub}</Text>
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
    <section
      aria-label="Build metrics"
      className="mb-4 grid grid-cols-[repeat(auto-fit,minmax(min(220px,100%),1fr))] gap-3 max-lg:grid-cols-2 max-sm:grid-cols-1"
    >
      <MetricCard label="RUNNING BUILDS" value={running} sub="ACTIVE PIPELINES" id="builds-running-count" />
      <MetricCard label="QUEUED BUILDS" value={queued} sub="PENDING DISPATCH" id="builds-queued-count" />
      <MetricCard label="COMPLETED BUILDS" value={completed} sub="FINISHED RUNS" id="builds-completed-count" />
      <MetricCard
        label="CHUNK PROGRESS"
        value={chunkProgress(index)}
        sub="COMPLETED / TOTAL"
        id="builds-chunks-progress"
        tone="ok"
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
      className="builds-toolbar-card mb-3 min-w-0 flex-row flex-wrap items-center justify-between gap-3"
    >
      <SearchInput
        ref={inputRef}
        id="builds-search-input"
        size="md"
        shortcut="/"
        placeholder="Search builds, repos, or objectives (press '/' to focus)..."
        aria-label="Search builds"
        autoComplete="off"
        spellCheck={false}
        value={search}
        onValueChange={onSearch}
        onClear={() => {
          onSearch('');
          inputRef.current?.focus();
        }}
        className="min-w-0 basis-64 flex-1"
      />
      <Toolbar.Root aria-label="Build queue actions">
        <Tooltip.Root>
          <Tooltip.Trigger
            render={
              <Toolbar.Button aria-label="Sync builds from Vanadis" onClick={onRefresh}>
                <Icon name="refresh" size={14} /> Sync
              </Toolbar.Button>
            }
          />
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup>Sync builds from Vanadis</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Toolbar.Root>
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
      variant="segmented"
      size="md"
      touchTarget
      wrap
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as BuildFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="mb-2.5 flex gap-2"
      aria-label="Build Queue Filter Pills"
    >
      {BUILD_FILTERS.map((pill) => (
        <Toggle
          key={pill}
          value={pill}
        >
          {pill}{' '}
          <Badge tone="neutral" data-slot="pill-count">
            {counts[pill]}
          </Badge>
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

function BuildsSkeleton() {
  return (
    <>
      <Text as="span" role="status" className="sr-only">Loading builds…</Text>
      {[0, 1, 2, 3].map((i) => (
        <Card
          key={i}
          variant="recessed"
          aria-hidden="true"
          data-slot="build-skeleton"
        >
          <div className="flex h-44 flex-col justify-between">
            <Skeleton variant="line" className="h-4 w-2/5" />
            <Skeleton variant="block" className="my-3 h-16 w-full" />
            <Skeleton variant="line" className="h-3.5 w-1/2" />
          </div>
        </Card>
      ))}
    </>
  );
}

function BuildsUnavailable({ error }: { readonly error: string }) {
  return (
    <Banner
      tone="danger"
      role="alert"
      className="builds-error-card"
    >
      <div className="flex w-full min-w-0 flex-row items-center justify-between gap-2 max-md:flex-col max-md:items-start">
        <Text as="span" size="sm" weight="medium">Unable to reach Vanadis</Text>
        <Text as="span" size="sm" className="min-w-0 wrap-anywhere">Error: {error}</Text>
      </div>
    </Banner>
  );
}

function NoBuilds() {
  return (
    <Card variant="recessed" className="builds-empty-card col-span-full flex-row items-center justify-between gap-3.5 max-md:flex-col max-md:items-start max-md:gap-2">
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <StatusDot tone="ok" />
        <Text as="div" size="sm" tone="ok" className="min-w-0 flex-1">No builds match your filters</Text>
      </div>
      <Text as="div" size="sm" tone="muted" className="shrink-0 max-md:shrink">No active or queued builds</Text>
    </Card>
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
    <div
      className="builds-grid grid min-w-0 grid-cols-1 gap-5"
      id="builds-grid"
      aria-busy={panel === 'loading' ? true : undefined}
    >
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

      <div className="mb-3 flex min-w-0 flex-wrap items-center justify-between gap-2 px-1">
        <Text
          as="span"
          size="xs"
          tone="muted"
          mono
          role="status"
          aria-live="polite"
          aria-atomic="true"
          id="builds-results-count"
          className="min-w-0"
        >
          {resultsLabel(visible.length, index.length)}
        </Text>
        <Text as="span" size="xs" tone="muted" mono className="inline-flex min-w-0 items-center gap-1.5">
          Press <Kbd>Esc</Kbd> to clear search
        </Text>
      </div>

      <section aria-label="Build queue" className="builds-grid-section mb-10 min-w-0">
        <BuildGrid builds={visible} />
      </section>
    </>
  );
}
