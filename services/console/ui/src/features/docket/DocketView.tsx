import { Button, Card, cn, EmptyState, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
import { memo, type RefObject, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { DocketScoredTaskDTO, DocketStatusFilter } from '../../api/types';
import { Icon } from '../../components/Icon';
import { useSearchShortcutTarget } from '../../hooks/useKeyboardShortcuts';
import { usePollingSync } from '../../hooks/usePollingSync';
import { useTabActive } from '../../hooks/useTabActive';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { syncDocketSearch, syncDocketTasks } from './data';
import { DEFAULT_STATUS, matchesStatus, normalizeQuery, resultsLabel, STATUS_PILLS, visibleTasks } from './model';
import { type CardTask, TaskCard } from './TaskCard';

// The drawer body ships in this chunk; App lazy-loads it from here.
export { TaskDetailPanel } from './TaskDetail';

/** The list re-fetches every 30s while the tab is shown. */
export const DOCKET_POLL_MS = 30000;

/** Typing pauses this long before a search request goes out. */
export const SEARCH_DEBOUNCE_MS = 300;

const EMPTY_HITS: readonly DocketScoredTaskDTO[] = Object.freeze([]);

const selectList = (s: ConsoleState) => s.docket.list;
const selectSearch = (s: ConsoleState) => s.docket.search;

/** `value` once it has held still for SEARCH_DEBOUNCE_MS; clearing it takes effect at once. */
function useDebouncedQuery(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const id = window.setTimeout(() => setSettled(value), SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(id);
  }, [value]);
  return value === '' ? '' : settled;
}

interface ToolbarProps {
  readonly search: string;
  readonly onSearch: (value: string) => void;
  readonly onRefresh: () => void;
  readonly inputRef: RefObject<HTMLInputElement | null>;
}

const DocketToolbar = memo(function DocketToolbar({ search, onSearch, onRefresh, inputRef }: ToolbarProps) {
  return (
    <Card
      variant="surface"
      size="sm"
      className="docket-toolbar mb-3 flex-row flex-wrap items-center justify-between gap-3 border-[var(--card-border)] px-[0.85rem] py-[0.6rem]"
    >
      <div className="toolbar-search-wrap relative flex min-w-[min(280px,100%)] flex-1 items-center">
        <span className="search-icon pointer-events-none absolute left-4 inline-flex items-center text-[0.95rem] text-accent opacity-80">
          <Icon name="search" />
        </span>
        <input
          ref={inputRef}
          type="search"
          id="docket-search-input"
          className="cyber-input min-h-[44px]"
          placeholder="Search tasks (press '/' to focus)..."
          aria-label="Search tasks"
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
          title="Sync Docket tasks"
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

const StatusPills = memo(function StatusPills({
  filter,
  onSelect,
}: {
  readonly filter: DocketStatusFilter;
  readonly onSelect: (filter: DocketStatusFilter) => void;
}) {
  const groupValue = useMemo(() => [filter], [filter]);
  return (
    <ToggleGroup
      variant="pill"
      size="sm"
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as DocketStatusFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="category-pills-bar docket-pills mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
      aria-label="Task status filter"
    >
      {STATUS_PILLS.map((pill) => (
        <Toggle
          key={pill.filter}
          value={pill.filter}
          variant="pill"
          size="sm"
          className={cn(
            'cat-pill h-auto min-h-[44px] cursor-pointer gap-[0.4rem] rounded-full border-[0.5px] px-[0.85rem] py-[0.4rem] font-[family-name:var(--font-mono)] text-[0.75rem] font-bold backdrop-blur-md transition-[background-color,border-color,color,box-shadow] duration-200 motion-reduce:transition-none',
            pill.filter === filter
              ? 'active border-[var(--pill-active-bg)] bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_3px_rgba(20,20,19,0.12)] data-[pressed]:border-[var(--pill-active-bg)] data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
              : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted hover:border-[var(--card-border-hover)] hover:text-ink',
          )}
        >
          {pill.label}
        </Toggle>
      ))}
    </ToggleGroup>
  );
});

/** Cards, a loading row before the first payload, or the empty / error row. */
function TaskCards({
  tasks,
  loaded,
  error,
  searching,
}: {
  readonly tasks: readonly CardTask[];
  readonly loaded: boolean;
  readonly error: string | null;
  readonly searching: boolean;
}) {
  let body;
  if (!loaded && error === null) {
    body = <Skeleton variant="block" count={3} label="Loading tasks..." className="docket-empty" />;
  } else if (!loaded) {
    body = (
      <EmptyState
        variant="dashed"
        size="sm"
        role="alert"
        description={
          <span className="text-[0.78rem] text-danger [overflow-wrap:anywhere]">Unable to reach Docket: {error}</span>
        }
        className="docket-empty docket-error border-[var(--card-border)] p-4 font-[family-name:var(--font-mono)] text-[0.78rem] text-danger [overflow-wrap:anywhere]"
      />
    );
  } else if (tasks.length === 0) {
    body = (
      <EmptyState
        variant="dashed"
        size="sm"
        description={
          <span className="text-[0.78rem] text-[var(--text-dim)]">{searching ? 'No matching tasks' : 'No tasks'}</span>
        }
        className="docket-empty border-[var(--card-border)] p-4 font-[family-name:var(--font-mono)] text-[0.78rem] text-[var(--text-dim)]"
      />
    );
  } else {
    body = tasks.map((t) => <TaskCard key={t.id} task={t} />);
  }
  return (
    <>
      <div className="results-telemetry-bar mb-3 flex items-center justify-between px-1 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)]">
        <span id="docket-results-count">{resultsLabel(tasks.length, searching)}</span>
        {loaded && error !== null ? (
          <span className="docket-error text-danger [overflow-wrap:anywhere]">Showing cached data — {error}</span>
        ) : null}
      </div>
      <div className="docket-list flex flex-col gap-[0.6rem]" aria-live="polite">
        {body}
      </div>
    </>
  );
}

/** One pill's task list, polled while its tab and pill are shown; keyed by pill so a switch fetches at once. */
function TaskList({ filter }: { readonly filter: DocketStatusFilter }) {
  const poll = useMemo(() => syncDocketTasks(filter), [filter]);
  usePollingSync(poll, DOCKET_POLL_MS, useTabActive());
  const { data, error } = useConsoleStore(selectList);
  const tasks = useMemo(() => visibleTasks(data, filter), [data, filter]);
  return <TaskCards tasks={tasks} loaded={data !== null} error={error} searching={false} />;
}

/** Search hits (score order) for one query and pill; keyed by both so each runs once. */
function SearchResults({ query, filter }: { readonly query: string; readonly filter: DocketStatusFilter }) {
  useEffect(() => {
    const controller = new AbortController();
    void syncDocketSearch(query, filter)(controller.signal);
    return () => controller.abort();
  }, [query, filter]);
  const { data, error } = useConsoleStore(selectSearch);
  const hits = data?.results ?? EMPTY_HITS;
  const tasks = useMemo(() => hits.filter((h) => matchesStatus(h.status, filter)), [hits, filter]);
  return <TaskCards tasks={tasks} loaded={data !== null} error={error} searching />;
}

/**
 * The read-only Docket tab: status pills, a debounced semantic search box, and the task list (or
 * the search hits while a query is set). Cards open the task drawer.
 */
export default function DocketView() {
  const [filter, setFilter] = useState<DocketStatusFilter>(DEFAULT_STATUS);
  const [search, setSearch] = useState('');
  const query = useDebouncedQuery(normalizeQuery(search));
  const inputRef = useRef<HTMLInputElement>(null);
  const inflight = useRef<AbortController | null>(null);
  useEffect(() => () => inflight.current?.abort(), [filter, query]);
  const clearSearch = useCallback(() => setSearch(''), []);
  useSearchShortcutTarget('docket', inputRef, clearSearch);

  const refresh = useCallback(() => {
    inflight.current?.abort();
    const controller = new AbortController();
    inflight.current = controller;
    if (query === '') {
      void syncDocketTasks(filter)(controller.signal);
    } else {
      void syncDocketSearch(query, filter)(controller.signal);
    }
  }, [query, filter]);

  return (
    <>
      <DocketToolbar search={search} onSearch={setSearch} onRefresh={refresh} inputRef={inputRef} />
      <StatusPills filter={filter} onSelect={setFilter} />
      <section className="docket-section mb-10">
        {query === '' ? (
          <TaskList key={filter} filter={filter} />
        ) : (
          <SearchResults key={`${filter}\u0000${query}`} query={query} filter={filter} />
        )}
      </section>
    </>
  );
}
