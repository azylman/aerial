import { Badge, Banner, Button, Card, cn, Icon, SearchInput, Skeleton, Text, Toggle, ToggleGroup, Tooltip } from '@aerial/ui';
import { lazy, memo, type RefObject, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { FactItem, FactsAPIResponse } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { VirtualList } from '../../components/VirtualList';
import { useSearchShortcutTarget } from '../../hooks/useKeyboardShortcuts';
import { useTabActive } from '../../hooks/useTabActive';
import { filterByAgent } from '../../store/selectors';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { syncFacts } from './data';
import { FactCard } from './FactCard';
import {
  categoryCounts,
  FACT_CATEGORIES,
  type FactCategory,
  filterFacts,
  type IndexedFact,
  indexFacts,
  memoryMetrics,
  memoryPhase,
  normalizeQuery,
  resultsLabel,
} from './model';

const EntityGraphView = lazy(() => import('./EntityGraphView'));
type MemorySubView = 'facts' | 'graph';

const EMPTY_FACTS: readonly FactItem[] = Object.freeze([]);

const selectData = (s: ConsoleState): FactsAPIResponse | null => s.memory.facts.data;
const selectFacts = (s: ConsoleState): readonly FactItem[] => s.memory.facts.data?.facts ?? EMPTY_FACTS;
const selectError = (s: ConsoleState): string | null => s.memory.facts.error;

/** Grid geometry from the memory card grid: repeat(auto-fill, minmax(340px, 1fr)) with a 1.25rem gap. */
const CARD_MIN_WIDTH = 340;
const CARD_GAP = 20;
/** A one-line fact card; the list switches to measured heights once any row has mounted. */
const CARD_ESTIMATE = 190;
const OVERSCAN_ROWS = 2;

/** Before the first payload the bar holds only the static ALL pill. */
const IDLE_CATEGORIES: readonly FactCategory[] = ['ALL'];

const SUMMARY_CARD_CLASS = 'gap-0';

const SUMMARY_LABEL_CLASS = 'mb-2 block';
const SUMMARY_VALUE_CLASS =
  'font-sans text-2xl font-extrabold tracking-wide text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'mt-1.5 block';

const GRAPH_LOADING_FALLBACK = (
  <div className="entity-graph-loading mb-8 grid grid-cols-[minmax(0,1fr)_340px] gap-4 max-[900px]:grid-cols-1" role="status" aria-busy="true">
    <Skeleton variant="block" className="min-h-[540px] max-[900px]:min-h-[400px]" />
    <Skeleton variant="block" className="min-h-[540px] max-[900px]:min-h-[400px]" />
  </div>
);

/**
 * When the archive was last synced, for the SYNCED label and card ages (every card
 * ages from this instant). Re-stamped whenever a new payload lands, and by `touch`
 * after a manual sync whose payload was identical.
 */
function useSyncStamp(data: FactsAPIResponse | null): readonly [number, () => void] {
  const [stamp, setStamp] = useState(() => ({ data, at: Date.now() }));
  if (stamp.data !== data) setStamp({ data, at: Date.now() });
  const touch = useCallback(() => setStamp((prev) => ({ data: prev.data, at: Date.now() })), []);
  return [stamp.at, touch];
}

/** Fetches now (SYNC ARCHIVE, RETRY); a newer click or unmount cancels the previous one. */
function useManualSync(onSynced: () => void): () => void {
  const inflight = useRef<AbortController | null>(null);
  useEffect(() => () => inflight.current?.abort(), []);
  return useCallback(() => {
    inflight.current?.abort();
    const controller = new AbortController();
    inflight.current = controller;
    void syncFacts(controller.signal).then(() => {
      if (!controller.signal.aborted && selectError(useConsoleStore.getState()) === null) onSynced();
    });
  }, [onSynced]);
}

interface MetricsProps {
  readonly index: readonly IndexedFact[];
  readonly syncedAt: number;
}

/** The four summary cards, including the sync status badge. */
const MemoryMetrics = memo(function MemoryMetrics({ index, syncedAt }: MetricsProps) {
  const data = useConsoleStore(selectData);
  const failed = useConsoleStore((s) => selectError(s) !== null);
  const metrics = memoryMetrics(data, index);
  return (
    <section className="mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2">
      <Card interactive className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>TOTAL MEMORY NODES</Text>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="memory-total-count">
          {metrics.total}
        </span>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>{metrics.reinforced}</Text>
      </Card>
      <Card interactive className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>PERMET SYNAPSE STORE</Text>{' '}
        <span id="memory-store-status" className={cn(SUMMARY_VALUE_CLASS, failed ? 'text-danger' : 'text-ok')}>
          {failed ? 'DEGRADED' : 'OPTIMAL'}
        </span>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>
          {data === null ? 'SYNCED' : `SYNCED ${new Date(syncedAt).toLocaleTimeString()}`}
        </Text>
      </Card>
      <Card interactive className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>AVG REINFORCEMENTS</Text>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="memory-avg-importance">
          {metrics.average}
        </span>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>EMPIRICAL ACTIVATION</Text>
      </Card>
      <Card interactive className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <Text as="span" size="xs" tone="muted" weight="bold" uppercase className={SUMMARY_LABEL_CLASS}>VECTOR EMBEDDING MODEL</Text>{' '}
        <span className={SUMMARY_VALUE_CLASS}>SENSES</span>{' '}
        <Text as="span" size="xs" tone="muted" className={SUMMARY_SUB_CLASS}>bge-small-en-v1.5 (384d)</Text>
      </Card>
    </section>
  );
});

interface ToolbarProps {
  readonly search: string;
  readonly onSearch: (value: string) => void;
  readonly onRefresh: () => void;
  readonly inputRef: RefObject<HTMLInputElement | null>;
}

/** Search box, clear and sync buttons; memoized so list updates never re-render it. */
const MemoryToolbar = memo(function MemoryToolbar({ search, onSearch, onRefresh, inputRef }: ToolbarProps) {
  return (
    <Card
      className="memory-toolbar-card mb-3 flex-row flex-wrap items-center gap-3"
    >
      <SearchInput
        ref={inputRef}
        id="memory-search-input"
        size="md"
        shortcut="/"
        placeholder="Search facts or node IDs (press '/' to focus)..."
        aria-label="Search memory facts"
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
              <Button variant="secondary" size="sm" onClick={onRefresh}>
                <span className="inline-flex items-center">
                  <Icon name="refresh" size={14} />
                </span>{' '}
                Sync
              </Button>
            }
          />
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup>Sync memory archive</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </div>
    </Card>
  );
});

interface PillsProps {
  readonly index: readonly IndexedFact[];
  readonly loaded: boolean;
  readonly category: FactCategory;
  readonly onSelect: (category: FactCategory) => void;
}

/** Category pills with their counts. */
const CategoryPills = memo(function CategoryPills({ index, loaded, category, onSelect }: PillsProps) {
  const counts = useMemo(() => categoryCounts(index), [index]);
  const groupValue = useMemo(() => [category], [category]);
  return (
    <ToggleGroup
      variant="segmented"
      size="sm"
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as FactCategory | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="mb-2.5 flex flex-wrap gap-2"
      aria-label="Category Filters"
    >
      {(loaded ? FACT_CATEGORIES : IDLE_CATEGORIES).map((cat) => (
        <Toggle
          key={cat}
          value={cat}
          variant="segmented"
          size="sm"
          className="gap-1.5"
        >
          {cat}{' '}
          <Badge tone="neutral" size="sm" data-slot="pill-count">
            {counts[cat]}
          </Badge>
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

function FactsSkeleton() {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      {[0, 1, 2, 3, 4, 5].map((i) => (
        <Card
          key={i}
          variant="recessed"
          aria-busy="true"
          data-slot="fact-skeleton"
        >
          <div className="flex h-[180px] flex-col justify-between">
            <Skeleton variant="line" className="h-[18px] w-[32%]" />
            <Skeleton variant="block" className="my-3 h-[50px] w-full" />
            <Skeleton variant="line" className="h-[14px] w-[48%]" />
          </div>
        </Card>
      ))}
    </div>
  );
}

function MemoryError({ message, onRetry }: { readonly message: string; readonly onRetry: () => void }) {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      <Banner
        tone="danger"
        role="alert"
        title={
          <>
            <Glyph name="bolt" /> Unable to reach memory store
          </>
        }
        action={
          <Button variant="secondary" size="sm" onClick={onRetry}>
            <span className="inline-flex items-center">
              <Icon name="bolt" size={14} />
            </span>{' '}
            Retry
          </Button>
        }
        className="col-span-full"
      >
        <p>{message}</p>
      </Banner>
    </div>
  );
}

function NoMatches() {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      <div
        data-empty-state="true"
        className="col-span-full flex min-w-0 flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border px-6 py-10 text-center text-sm"
      >
        <span aria-hidden="true" className="mb-2.5 inline-flex shrink-0 text-2xl text-ink-muted">
          <Glyph name="sparkle" />
        </span>
        <div className="max-w-md min-w-0 space-y-1">
          <Text as="div" size="sm" weight="bold">No memory facts match your filters</Text>
          <Text size="xs" tone="muted" className="mt-1.5">
            Try adjusting your keyword filter or switching category pills.
          </Text>
        </div>
      </div>
    </div>
  );
}

const factKey = (f: IndexedFact): string => String(f.fact.id);

interface ListProps {
  readonly facts: readonly IndexedFact[];
  readonly query: string;
  readonly now: number;
}

/** The windowed card grid; only cards near the viewport are mounted. */
const FactList = memo(function FactList({ facts, query, now }: ListProps) {
  const renderItem = useCallback(
    (f: IndexedFact) => <FactCard fact={f.fact} count={f.count} query={query} now={now} />,
    [query, now],
  );
  return (
    <VirtualList
      items={facts}
      getKey={factKey}
      estimateHeight={CARD_ESTIMATE}
      overscan={OVERSCAN_ROWS}
      renderItem={renderItem}
      minItemWidth={CARD_MIN_WIDTH}
      gap={CARD_GAP}
      className="memory-list mb-8"
      ariaLabel="Memory facts"
    />
  );
});

/**
 * The memory archive view (#memory-view). Pill and search are local state; the visible list derives from the
 * deferred search, so a keystroke paints the input at once and the list follows as a background
 * render. Facts are indexed and sorted once per payload, filtered in one pass per change and
 * rendered through VirtualList, so the archive's cost no longer grows with its size.
 */
export default function MemoryView() {
  const data = useConsoleStore(selectData);
  const rawFacts = useConsoleStore(selectFacts);
  const selectedAgent = useConsoleStore((s) => s.selectedAgent);
  const facts = useMemo(() => filterByAgent(rawFacts, selectedAgent), [rawFacts, selectedAgent]);
  const error = useConsoleStore(selectError);
  const [syncedAt, touchSynced] = useSyncStamp(data);
  const refresh = useManualSync(touchSynced);

  // Full facts load on first visit to #memory (or retry after a failed load).
  // syncFacts joins boot's in-flight request on #memory deep links instead of issuing a second one.
  // The view stays mounted while hidden, so "opening" is each switch to an active tab.
  const tabActive = useTabActive();
  useEffect(() => {
    if (!tabActive) return;
    if (useConsoleStore.getState().memory.facts.data === null) refresh();
  }, [refresh, tabActive]);

  const [subView, setSubView] = useState<MemorySubView>('facts');
  const [category, setCategory] = useState<FactCategory>('ALL');
  const [search, setSearch] = useState('');
  const deferred = useDeferredValue(search);
  const query = normalizeQuery(deferred);
  const inputRef = useRef<HTMLInputElement>(null);
  const clearSearch = useCallback(() => setSearch(''), []);
  useSearchShortcutTarget('memory', inputRef, clearSearch);

  const index = useMemo(() => indexFacts(facts), [facts]);
  const visible = useMemo(() => filterFacts(index, category, query), [index, category, query]);
  const phase = memoryPhase(data !== null, error, visible.length);

  const subViewValue = useMemo(() => [subView], [subView]);

  return (
    <>
      <ToggleGroup
        variant="segmented"
        size="sm"
        value={subViewValue}
        onValueChange={(next) => {
          const value = next[0] as MemorySubView | undefined;
          if (value !== undefined) setSubView(value);
        }}
        className="memory-subview-bar mb-4 self-start"
        aria-label="Memory view mode"
      >
        <Toggle
          value="facts"
          variant="segmented"
          size="sm"
          className={cn('memory-subview-btn', subView === 'facts' && 'active')}
        >
          Facts
        </Toggle>
        <Toggle
          value="graph"
          variant="segmented"
          size="sm"
          className={cn('memory-subview-btn', subView === 'graph' && 'active')}
        >
          Entity Graph
        </Toggle>
      </ToggleGroup>

      {subView === 'graph' ? (
        <Suspense fallback={GRAPH_LOADING_FALLBACK}>
          <EntityGraphView />
        </Suspense>
      ) : (
        <>
          <MemoryMetrics index={index} syncedAt={syncedAt} />

          <MemoryToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />

          <CategoryPills index={index} loaded={data !== null} category={category} onSelect={setCategory} />

          <div className="mb-3 flex items-center justify-between px-1">
            <Text as="span" size="xs" tone="muted" mono tabular id="memory-results-count" aria-live="polite">
              {resultsLabel(visible.length, index.length)}
            </Text>
            <span className="opacity-70">
              <Text as="span" size="xs" tone="muted" mono tabular>Press Esc to clear search</Text>
            </span>
          </div>

          {phase === 'loading' ? <FactsSkeleton /> : null}
          {phase === 'error' ? <MemoryError message={error ?? ''} onRetry={refresh} /> : null}
          {phase === 'empty' ? <NoMatches /> : null}
          {phase === 'ready' ? <FactList facts={visible} query={deferred.trim()} now={syncedAt} /> : null}
        </>
      )}
    </>
  );
}
