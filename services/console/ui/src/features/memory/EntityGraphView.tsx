import { Banner, Button, Card, cn, EmptyState, Skeleton, Toggle, ToggleGroup } from '@aerial/ui';
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { EntityGraphAPIResponse, EntityGraphEdge, EntityGraphNode } from '../../api/types';
import { Icon } from '../../components/Icon';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { syncEntityGraph } from './data';
import { EntityGraphCanvas } from './EntityGraphCanvas';
import { EntityInspector } from './EntityInspector';
import {
  computeEntityGraphLayout,
  computeNeighborhood,
  ENTITY_KINDS,
  type EntityKindFilter,
  entityKindCounts,
  filterEntityGraph,
  selectDefaultHubEntity,
} from './graphLayout';

const EMPTY_NODES: readonly EntityGraphNode[] = Object.freeze([]);
const EMPTY_EDGES: readonly EntityGraphEdge[] = Object.freeze([]);

const selectGraphData = (s: ConsoleState): EntityGraphAPIResponse | null => s.memory.graph.data;
const selectGraphError = (s: ConsoleState): string | null => s.memory.graph.error;

const SECONDARY_BTN_CLASS =
  'cyber-btn-secondary min-h-[36px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] px-4 py-[0.55rem] font-[family-name:var(--font-mono)] text-[0.8rem] font-bold text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-md hover:border-[var(--card-border-hover)] hover:bg-surface-elevated';

export default function EntityGraphView() {
  const data = useConsoleStore(selectGraphData);
  const error = useConsoleStore(selectGraphError);

  const [kindFilter, setKindFilter] = useState<EntityKindFilter>('ALL');
  const [search, setSearch] = useState('');
  const deferredSearch = useDeferredValue(search);
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [focusRequest, setFocusRequest] = useState<{ readonly id: number; readonly nonce: number } | null>(null);
  const inflightRef = useRef<AbortController | null>(null);

  const refresh = useCallback(() => {
    inflightRef.current?.abort();
    const controller = new AbortController();
    inflightRef.current = controller;
    void syncEntityGraph(controller.signal);
  }, []);

  useEffect(() => {
    const { data: cached, error: cachedErr } = useConsoleStore.getState().memory.graph;
    if (cached === null && cachedErr === null) {
      refresh();
    }
    return () => {
      inflightRef.current?.abort();
    };
  }, [refresh]);

  const allEntities = data?.entities ?? EMPTY_NODES;
  const allEdges = data?.edges ?? EMPTY_EDGES;

  const counts = useMemo(() => entityKindCounts(allEntities), [allEntities]);

  const filtered = useMemo(
    () => filterEntityGraph(allEntities, allEdges, kindFilter, deferredSearch),
    [allEntities, allEdges, kindFilter, deferredSearch],
  );

  const layout = useMemo(
    () => computeEntityGraphLayout(filtered.entities, filtered.edges),
    [filtered.entities, filtered.edges],
  );

  const defaultHubId = useMemo(
    () => selectDefaultHubEntity(filtered.entities, filtered.edges),
    [filtered.entities, filtered.edges],
  );

  const activeSelectedId = useMemo(() => {
    if (selectedId !== null && filtered.entities.some((e) => e.id === selectedId)) {
      return selectedId;
    }
    return null;
  }, [selectedId, filtered.entities]);

  const selectedEntity = useMemo(
    () => (activeSelectedId === null ? null : filtered.entities.find((e) => e.id === activeSelectedId) ?? null),
    [activeSelectedId, filtered.entities],
  );

  const canvasNeighborhood = useMemo(
    () => computeNeighborhood(activeSelectedId, filtered.edges),
    [activeSelectedId, filtered.edges],
  );

  const inspectorNeighborhood = useMemo(
    () => computeNeighborhood(activeSelectedId, allEdges),
    [activeSelectedId, allEdges],
  );

  const handleSelectEntity = useCallback((id: number | null) => {
    setSelectedId((prev) => (id !== null && prev === id ? null : id));
  }, []);

  const handleNavigateEntity = useCallback(
    (id: number) => {
      if (!filtered.entities.some((e) => e.id === id)) {
        setKindFilter('ALL');
        setSearch('');
      }
      setSelectedId(id);
      setFocusRequest((prev) => ({ id, nonce: (prev?.nonce ?? 0) + 1 }));
    },
    [filtered.entities],
  );

  const kindGroupValue = useMemo(() => [kindFilter], [kindFilter]);

  const phase: 'loading' | 'error' | 'empty' | 'ready' =
    error !== null && data === null
      ? 'error'
      : data === null
        ? 'loading'
        : filtered.entities.length === 0
          ? 'empty'
          : 'ready';

  return (
    <div className="entity-graph-view flex min-w-0 max-w-full flex-col gap-2">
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
            type="text"
            className="cyber-input"
            placeholder="Search entities, aliases, or linked facts..."
            aria-label="Search entity graph"
            autoComplete="off"
            spellCheck={false}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          {search !== '' ? (
            <button
              type="button"
              className="search-clear-btn absolute right-3 inline-flex cursor-pointer items-center border-none bg-transparent text-[1.3rem] leading-none text-ink-muted hover:text-accent"
              aria-label="Clear entity search"
              onClick={() => setSearch('')}
            >
              <Icon name="x" size={18} />
            </button>
          ) : null}
        </div>
        <div className="toolbar-actions flex items-center gap-2">
          <Button variant="secondary" size="sm" className={SECONDARY_BTN_CLASS} title="Sync entity graph" onClick={refresh}>
            <span className="refresh-icon inline-flex items-center">
              <Icon name="refresh" />
            </span>{' '}
            Sync
          </Button>
        </div>
      </Card>

      <ToggleGroup
        variant="pill"
        size="sm"
        value={kindGroupValue}
        onValueChange={(next) => {
          const value = next[0] as EntityKindFilter | undefined;
          if (value !== undefined) setKindFilter(value);
        }}
        className="category-pills-bar mb-[0.65rem] flex flex-wrap gap-[0.45rem]"
        aria-label="Entity kind filters"
      >
        {ENTITY_KINDS.map((kind) => (
          <Toggle
            key={kind}
            value={kind}
            variant="pill"
            size="sm"
            className={cn(
              'cat-pill h-auto min-h-0 cursor-pointer gap-[0.4rem] rounded-full border-[0.5px] px-[0.85rem] py-[0.4rem] font-[family-name:var(--font-mono)] text-[0.75rem] font-bold backdrop-blur-md transition-[background-color,border-color,color,box-shadow] duration-200 motion-reduce:transition-none',
              kind === kindFilter
                ? 'active border-[var(--pill-active-bg)] bg-[var(--pill-active-bg)] text-[var(--pill-active-fg)] shadow-[0_1px_3px_rgba(20,20,19,0.12)] data-[pressed]:border-[var(--pill-active-bg)] data-[pressed]:bg-[var(--pill-active-bg)] data-[pressed]:text-[var(--pill-active-fg)]'
                : 'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted hover:border-[var(--card-border-hover)] hover:text-ink',
            )}
          >
            {kind.toUpperCase()} <span className="pill-count tabular-nums">{counts[kind]}</span>
          </Toggle>
        ))}
      </ToggleGroup>

      <div className="results-telemetry-bar mb-3 flex items-center justify-between px-1 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)] tabular-nums max-[900px]:flex-wrap max-[900px]:gap-x-3 max-[900px]:gap-y-[0.35rem]">
        <span aria-live="polite">
          SHOWING {filtered.entities.length} / {allEntities.length} ENTITIES · {filtered.edges.length} EDGES
        </span>
        <span className="telemetry-hint opacity-70">Drag canvas to pan · Scroll to zoom</span>
      </div>

      {error !== null && data !== null ? (
        <Banner
          tone="danger"
          size="sm"
          className="entity-graph-inline-alert items-center rounded-[8px] border-[rgb(var(--ae-danger-rgb)/0.4)] bg-[rgb(var(--ae-danger-rgb)/0.14)] text-[0.82rem] text-ink"
          action={
            <Button variant="secondary" size="sm" className={SECONDARY_BTN_CLASS} onClick={refresh}>
              Retry
            </Button>
          }
        >
          Unable to refresh entity graph: {error}
        </Banner>
      ) : null}

      {phase === 'loading' ? (
        <div className="entity-graph-loading mb-8 grid grid-cols-[minmax(0,1fr)_340px] gap-4 max-[900px]:grid-cols-1" role="status" aria-busy="true">
          <Skeleton variant="block" className="skeleton-box entity-graph-skeleton-canvas min-h-[540px] rounded-xl bg-[var(--ae-glass-inset)] max-[900px]:min-h-[400px]" />
          <Skeleton variant="block" className="skeleton-box entity-graph-skeleton-panel min-h-[540px] rounded-xl bg-[var(--ae-glass-inset)] max-[900px]:min-h-[400px]" />
        </div>
      ) : null}

      {phase === 'error' ? (
        <div
          className="permet-alert-box col-span-full rounded-xl border border-[var(--accent-crimson)] bg-[rgb(var(--ae-danger-rgb)/0.06)] px-6 py-10 text-center"
          role="alert"
        >
          <h3 className="mb-2 font-[family-name:var(--font-heading)] text-[1.25rem] font-bold tracking-[0.5px] text-[var(--accent-crimson)]">
            Unable to reach entity graph
          </h3>
          <p className="mb-6 text-[0.85rem] text-ink-muted">{error ?? 'Unknown error'}</p>
          <Button variant="secondary" size="sm" className={cn(SECONDARY_BTN_CLASS, 'mx-auto')} onClick={refresh}>
            Retry
          </Button>
        </div>
      ) : null}

      {phase === 'empty' ? (
        <EmptyState
          variant="dashed"
          size="md"
          title={
            <span className="empty-state-title font-bold text-ink">
              {allEntities.length === 0 ? 'No entities in memory graph yet' : 'No entities match your filters'}
            </span>
          }
          description={
            <span className="empty-state-hint mt-1.5 block text-[0.75rem] text-[var(--text-dim)]">
              {allEntities.length === 0
                ? 'Entities and relationships will appear here as memory extracts them.'
                : 'Try clearing your search query or selecting ALL entity kinds.'}
            </span>
          }
          className="empty-state-box col-span-full border-[var(--card-border)] px-6 py-12 text-ink-muted"
        />
      ) : null}

      {phase === 'ready' ? (
        <div className="entity-graph-workspace mb-8 grid min-h-[540px] grid-cols-[minmax(0,1fr)_340px] items-stretch gap-4 max-[900px]:grid-cols-1">
          <EntityGraphCanvas
            layout={layout}
            selectedId={activeSelectedId}
            initialFocusId={defaultHubId}
            neighborhood={canvasNeighborhood}
            focusRequest={focusRequest}
            onSelectEntity={handleSelectEntity}
          />
          <EntityInspector
            entity={selectedEntity}
            neighborhood={inspectorNeighborhood}
            onNavigateEntity={handleNavigateEntity}
          />
        </div>
      ) : null}
    </div>
  );
}
