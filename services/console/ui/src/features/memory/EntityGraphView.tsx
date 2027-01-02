import { Badge, Banner, Button, Card, Heading, Icon, SearchInput, Skeleton, Text, Toggle, ToggleGroup } from '@aerial/ui';
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import type { EntityGraphAPIResponse, EntityGraphEdge, EntityGraphNode } from '../../api/types';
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
        className="mb-3 flex-row flex-wrap items-center gap-3"
      >
        <SearchInput
          size="md"
          placeholder="Search entities, aliases, or linked facts..."
          aria-label="Search entity graph"
          clearLabel="Clear entity search"
          autoComplete="off"
          spellCheck={false}
          value={search}
          onValueChange={setSearch}
          onClear={() => setSearch('')}
          className="min-w-[min(280px,100%)] flex-1"
        />
        <div className="toolbar-actions flex items-center gap-2">
          <Button variant="secondary" size="sm" touchTarget title="Sync entity graph" onClick={refresh}>
            <Icon name="refresh" size={14} /> Sync
          </Button>
        </div>
      </Card>

      <ToggleGroup
        variant="segmented"
        size="sm"
        touchTarget
        value={kindGroupValue}
        onValueChange={(next) => {
          const value = next[0] as EntityKindFilter | undefined;
          if (value !== undefined) setKindFilter(value);
        }}
        className="mb-2.5 flex max-w-full flex-wrap gap-2"
        aria-label="Entity kind filters"
      >
        {ENTITY_KINDS.map((kind) => (
          <Toggle
            key={kind}
            value={kind}
            variant="segmented"
            size="sm"
            className="gap-1.5"
          >
            {kind.toUpperCase()}{' '}
            <Badge tone="neutral">
              {counts[kind]}
            </Badge>
          </Toggle>
        ))}
      </ToggleGroup>

      <div className="mb-3 flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-1">
        <Text as="span" size="xs" tone="muted" mono tabular aria-live="polite">
          SHOWING {filtered.entities.length} / {allEntities.length} ENTITIES · {filtered.edges.length} EDGES
        </Text>
        <Text as="span" size="xs" tone="muted" mono tabular>
          Drag canvas to pan · Scroll to zoom
        </Text>
      </div>

      {error !== null && data !== null ? (
        <Banner
          tone="danger"
          className="mb-3 items-center"
          action={
            <Button variant="secondary" size="sm" touchTarget onClick={refresh}>
              Retry
            </Button>
          }
        >
          Unable to refresh entity graph: {error}
        </Banner>
      ) : null}

      {phase === 'loading' ? (
        <div
          className="entity-graph-loading mb-8 grid grid-cols-[minmax(0,1fr)_340px] gap-4 max-lg:grid-cols-1"
          role="status"
          aria-busy="true"
          aria-label="Loading entity graph"
        >
          <span className="sr-only">Loading entity graph…</span>
          <Skeleton variant="block" className="min-h-80 lg:min-h-135" />
          <Skeleton variant="block" className="min-h-80 lg:min-h-135" />
        </div>
      ) : null}

      {phase === 'error' ? (
        <Banner
          tone="danger"
          role="alert"
          title="Unable to reach entity graph"
          action={
            <Button variant="secondary" size="sm" touchTarget onClick={refresh}>
              Retry
            </Button>
          }
          className="col-span-full"
        >
          {error ?? 'Unknown error'}
        </Banner>
      ) : null}

      {phase === 'empty' ? (
        <Card variant="recessed" data-empty-state="true" className="col-span-full items-center justify-center gap-3">
          <div className="max-w-md min-w-0 space-y-1">
            <Heading level={3} size="sm" align="center">
              {allEntities.length === 0 ? 'No entities in memory graph yet' : 'No entities match your filters'}
            </Heading>
            <Text size="xs" tone="muted" align="center" className="mt-1.5">
              {allEntities.length === 0
                ? 'Entities and relationships will appear here as memory extracts them.'
                : 'Try clearing your search query or selecting ALL entity kinds.'}
            </Text>
          </div>
        </Card>
      ) : null}

      {phase === 'ready' ? (
        <div className="entity-graph-workspace mb-8 grid min-w-0 grid-cols-[minmax(0,1fr)_340px] items-stretch gap-4 max-lg:grid-cols-1 lg:min-h-135">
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
