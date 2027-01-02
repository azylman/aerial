import { Banner, Card, Icon, SearchInput, Skeleton, Text, Toggle, ToggleGroup, Toolbar } from '@aerial/ui';
import { memo, type RefObject, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { DocketScoredTaskDTO, DocketStatusFilter } from '../../api/types';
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
      className="docket-toolbar mb-3 flex-row flex-wrap items-center justify-between gap-3"
    >
      <SearchInput
        ref={inputRef}
        id="docket-search-input"
        size="md"
        shortcut="/"
        placeholder="Search tasks (press '/' to focus)..."
        aria-label="Search tasks"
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
      <Toolbar.Root aria-label="Docket actions">
        <Toolbar.Button aria-label="Sync Docket tasks" title="Sync Docket tasks" onClick={onRefresh}>
          <Icon name="refresh" size={14} /> Sync
        </Toolbar.Button>
      </Toolbar.Root>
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
      variant="segmented"
      size="md"
      touchTarget
      wrap
      value={groupValue}
      onValueChange={(next) => {
        const value = next[0] as DocketStatusFilter | undefined;
        if (value !== undefined) onSelect(value);
      }}
      className="docket-pills mb-2.5 flex gap-2"
      aria-label="Task status filter"
    >
      {STATUS_PILLS.map((pill) => (
        <Toggle
          key={pill.filter}
          value={pill.filter}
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
      <Banner
        tone="danger"
        role="alert"
        className="docket-empty docket-error"
      >
        <Text as="span" size="sm" className="wrap-anywhere">Unable to reach Docket: {error}</Text>
      </Banner>
    );
  } else if (tasks.length === 0) {
    body = (
      <Card variant="recessed" className="docket-empty items-center justify-center gap-2">
        <Text size="xs" tone="muted" align="center">
          {searching ? 'No matching tasks' : 'No tasks'}
        </Text>
      </Card>
    );
  } else {
    body = tasks.map((t) => <TaskCard key={t.id} task={t} />);
  }
  return (
    <>
      <div className="mb-3 flex min-w-0 flex-wrap items-center justify-between gap-2 px-1">
        <Text
          as="span"
          size="xs"
          tone="muted"
          mono
          tabular
          role="status"
          aria-live="polite"
          aria-atomic="true"
          id="docket-results-count"
          className="min-w-0"
        >
          {resultsLabel(tasks.length, searching)}
        </Text>
        {loaded && error !== null ? (
          <Text as="span" size="xs" tone="danger" mono role="alert" className="docket-error min-w-0 wrap-anywhere">Showing cached data — {error}</Text>
        ) : null}
      </div>
      <div
        className="docket-list flex min-w-0 flex-col gap-2.5"
        aria-busy={!loaded && error === null ? true : undefined}
      >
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
      <section aria-label="Docket tasks" className="docket-section mb-10 min-w-0">
        {query === '' ? (
          <TaskList key={filter} filter={filter} />
        ) : (
          <SearchResults key={`${filter}\u0000${query}`} query={query} filter={filter} />
        )}
      </section>
    </>
  );
}
