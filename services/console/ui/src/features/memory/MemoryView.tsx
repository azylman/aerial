import { Button, Card, cn, EmptyState, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
import { lazy, memo, type RefObject, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { FactItem, FactsAPIResponse } from '../../api/types';
import { Glyph } from '../../components/Glyph';
import { Icon } from '../../components/Icon';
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

const SUMMARY_CARD_CLASS =
  'summary-card gap-0 border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.85rem] shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] transition-[border-color,box-shadow,transform] duration-300 hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] motion-reduce:transition-none motion-reduce:hover:translate-y-0';

const SUMMARY_LABEL_CLASS = 'label mb-2 block text-[0.7rem] font-bold tracking-[1px] text-ink-muted';
const SUMMARY_VALUE_CLASS =
  'value font-[family-name:var(--font-heading)] text-[1.6rem] font-extrabold tracking-[0.5px] text-ink tabular-nums';
const SUMMARY_SUB_CLASS = 'sub-label mt-[0.4rem] block text-[0.7rem] text-[var(--text-dim)]';

const SECONDARY_BTN_CLASS =
  'cyber-btn-secondary min-h-[36px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.55rem] font-[family-name:var(--font-mono)] text-[0.8rem] font-bold text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md hover:border-[var(--card-border-hover)] hover:bg-surface-elevated';

const GRAPH_LOADING_FALLBACK = (
  <div className="entity-graph-loading mb-8 grid grid-cols-[minmax(0,1fr)_340px] gap-4 max-[900px]:grid-cols-1" role="status" aria-busy="true">
    <Skeleton variant="block" className="skeleton-box entity-graph-skeleton-canvas min-h-[540px] rounded-xl bg-[var(--ae-glass-inset)] max-[900px]:min-h-[400px]" />
    <Skeleton variant="block" className="skeleton-box entity-graph-skeleton-panel min-h-[540px] rounded-xl bg-[var(--ae-glass-inset)] max-[900px]:min-h-[400px]" />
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
    <section className="summary-bar mb-4 grid grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-3 max-lg:grid-cols-2 max-md:grid-cols-2">
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>TOTAL MEMORY NODES</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="memory-total-count">
          {metrics.total}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>{metrics.reinforced}</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>PERMET SYNAPSE STORE</span>{' '}
        <span className={failed ? `text-danger ${SUMMARY_VALUE_CLASS}` : `text-success ${SUMMARY_VALUE_CLASS}`}>
          {failed ? 'DEGRADED' : 'OPTIMAL'}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>
          {data === null ? 'SYNCED' : `SYNCED ${new Date(syncedAt).toLocaleTimeString()}`}
        </span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>AVG REINFORCEMENTS</span>{' '}
        <span className={SUMMARY_VALUE_CLASS} id="memory-avg-importance">
          {metrics.average}
        </span>{' '}
        <span className={SUMMARY_SUB_CLASS}>EMPIRICAL ACTIVATION</span>
      </Card>
      <Card variant="glass" size="sm" className={SUMMARY_CARD_CLASS}>
        <div className="card-glow" />
        <span className={SUMMARY_LABEL_CLASS}>VECTOR EMBEDDING MODEL</span>{' '}
        <span className={SUMMARY_VALUE_CLASS}>SENSES</span>{' '}
        <span className={SUMMARY_SUB_CLASS}>bge-small-en-v1.5 (384d)</span>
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
      variant="surface"
      size="sm"
      className="memory-toolbar-card mb-3 flex-row flex-wrap items-center gap-3 border-[var(--card-border)] bg-[var(--card-bg)] px-[0.85rem] py-[0.6rem] shadow-none"
    >
      <div className="toolbar-search-wrap relative flex min-w-[min(280px,100%)] flex-1 items-center">
        <span className="search-icon pointer-events-none absolute left-4 inline-flex items-center text-[0.95rem] text-accent opacity-80">
          <Icon name="search" />
        </span>
        <input
          ref={inputRef}
          type="text"
          id="memory-search-input"
          className="cyber-input"
          placeholder="Search facts or node IDs (press '/' to focus)..."
          aria-label="Search memory facts"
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
        <Button variant="secondary" size="sm" className={SECONDARY_BTN_CLASS} title="Sync memory archive" onClick={onRefresh}>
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
      variant="pill"
      size="sm"
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as FactCategory | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="category-pills-bar mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
      aria-label="Category Filters"
    >
      {(loaded ? FACT_CATEGORIES : IDLE_CATEGORIES).map((cat) => (
        <Toggle
          key={cat}
          value={cat}
          variant="pill"
          size="sm"
          className={cn(
            'cat-pill h-auto min-h-0 cursor-pointer gap-[0.4rem] rounded-full border-[0.5px] px-[0.85rem] py-[0.4rem] font-[family-name:var(--font-mono)] text-[0.75rem] font-bold backdrop-blur-md transition-[background-color,border-color,color,box-shadow] duration-200 motion-reduce:transition-none',
            cat === category
              ? 'active border-[var(--pill-active-bg)] bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_3px_rgba(20,20,19,0.12)] data-[pressed]:border-[var(--pill-active-bg)] data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
              : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted hover:border-[var(--card-border-hover)] hover:text-ink',
          )}
        >
          {cat} <span className="pill-count tabular-nums">{counts[cat]}</span>
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

function FactsSkeleton() {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      {[0, 1, 2, 3, 4, 5].map((i) => (
        <div
          key={i}
          aria-busy="true"
          className="fact-card-skeleton relative flex h-[180px] flex-col justify-between overflow-hidden rounded-xl border border-dashed border-[var(--card-border)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md"
        >
          <Skeleton variant="line" className="skeleton-box skeleton-node-title h-[18px] w-[32%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
          <Skeleton variant="block" className="skeleton-box skeleton-node-body my-3 h-[50px] w-full rounded-[4px] bg-[var(--ae-glass-inset)]" />
          <Skeleton variant="line" className="skeleton-box skeleton-node-meta h-[14px] w-[48%] rounded-[4px] bg-[var(--ae-glass-inset)]" />
        </div>
      ))}
    </div>
  );
}

function MemoryError({ message, onRetry }: { readonly message: string; readonly onRetry: () => void }) {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      <div className="permet-alert-box col-span-full rounded-xl border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.06)] px-6 py-10 text-center">
        <h3 className="mb-2 font-[family-name:var(--font-heading)] text-[1.25rem] font-bold tracking-[0.5px] text-[var(--accent-crimson)]">
          <Glyph name="bolt" /> Unable to reach memory store
        </h3>
        <p className="mb-6 text-[0.85rem] text-ink-muted">{message}</p>
        <Button variant="secondary" size="sm" className={cn(SECONDARY_BTN_CLASS, 'mx-auto')} onClick={onRetry}>
          <span className="refresh-icon inline-flex items-center">
            <Icon name="bolt" />
          </span>{' '}
          Retry
        </Button>
      </div>
    </div>
  );
}

function NoMatches() {
  return (
    <div className="memory-grid mb-8 grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-5">
      <EmptyState
        variant="dashed"
        size="md"
        icon={<span className="empty-state-glyph mb-[0.6rem] inline-flex text-[1.6rem]"><Glyph name="sparkle" /></span>}
        title={<span className="empty-state-title font-bold text-ink">No memory facts match your filters</span>}
        description={
          <span className="empty-state-hint mt-1.5 block text-[0.75rem] text-[var(--text-dim)]">
            Try adjusting your keyword filter or switching category pills.
          </span>
        }
        className="empty-state-box col-span-full border-[var(--card-border)] px-6 py-12 text-ink-muted"
      />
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
        className="memory-subview-bar mb-4 inline-flex items-center gap-1 self-start rounded-[10px] border border-border bg-surface p-1"
        aria-label="Memory view mode"
      >
        <Toggle
          value="facts"
          variant="segmented"
          size="sm"
          className={cn(
            'memory-subview-btn h-auto min-h-0 cursor-pointer rounded-[7px] border px-[0.9rem] py-[0.42rem] text-[0.82rem] font-bold shadow-none transition-[opacity,transform,color] duration-150 ease-out motion-reduce:transition-none',
            subView === 'facts'
              ? 'active border-[rgb(var(--ae-accent-rgb)/0.4)] bg-[rgb(var(--ae-accent-rgb)/0.16)] text-ink data-[pressed]:border-[rgb(var(--ae-accent-rgb)/0.4)] data-[pressed]:bg-[rgb(var(--ae-accent-rgb)/0.16)] data-[pressed]:text-ink data-[pressed]:shadow-none'
              : 'border-transparent bg-transparent text-ink-muted hover:text-ink',
          )}
        >
          Facts
        </Toggle>
        <Toggle
          value="graph"
          variant="segmented"
          size="sm"
          className={cn(
            'memory-subview-btn h-auto min-h-0 cursor-pointer rounded-[7px] border px-[0.9rem] py-[0.42rem] text-[0.82rem] font-bold shadow-none transition-[opacity,transform,color] duration-150 ease-out motion-reduce:transition-none',
            subView === 'graph'
              ? 'active border-[rgb(var(--ae-accent-rgb)/0.4)] bg-[rgb(var(--ae-accent-rgb)/0.16)] text-ink data-[pressed]:border-[rgb(var(--ae-accent-rgb)/0.4)] data-[pressed]:bg-[rgb(var(--ae-accent-rgb)/0.16)] data-[pressed]:text-ink data-[pressed]:shadow-none'
              : 'border-transparent bg-transparent text-ink-muted hover:text-ink',
          )}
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

          <div className="results-telemetry-bar mb-3 flex items-center justify-between px-1 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)] tabular-nums">
            <span aria-live="polite">{resultsLabel(visible.length, index.length)}</span>
            <span className="telemetry-hint opacity-70">Press Esc to clear search</span>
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
