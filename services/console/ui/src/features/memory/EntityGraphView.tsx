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
import './entityGraph.css';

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

  const phase: 'loading' | 'error' | 'empty' | 'ready' =
    error !== null && data === null
      ? 'error'
      : data === null
        ? 'loading'
        : filtered.entities.length === 0
          ? 'empty'
          : 'ready';

  return (
    <div className="entity-graph-view">
      <section className="memory-toolbar-card">
        <div className="toolbar-search-wrap">
          <span className="search-icon">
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
              className="search-clear-btn"
              aria-label="Clear entity search"
              onClick={() => setSearch('')}
            >
              <Icon name="x" size={18} />
            </button>
          ) : null}
        </div>
        <div className="toolbar-actions">
          <button type="button" className="cyber-btn-secondary" title="Sync entity graph" onClick={refresh}>
            <span className="refresh-icon">
              <Icon name="refresh" />
            </span>{' '}
            Sync
          </button>
        </div>
      </section>

      <div className="category-pills-bar" role="toolbar" aria-label="Entity kind filters">
        {ENTITY_KINDS.map((kind) => (
          <button
            key={kind}
            type="button"
            className={kind === kindFilter ? 'cat-pill active' : 'cat-pill'}
            aria-pressed={kind === kindFilter}
            onClick={() => setKindFilter(kind)}
          >
            {kind.toUpperCase()} <span className="pill-count">{counts[kind]}</span>
          </button>
        ))}
      </div>

      <div className="results-telemetry-bar">
        <span aria-live="polite">
          SHOWING {filtered.entities.length} / {allEntities.length} ENTITIES · {filtered.edges.length} EDGES
        </span>
        <span className="telemetry-hint">Drag canvas to pan · Scroll to zoom</span>
      </div>

      {error !== null && data !== null ? (
        <div className="entity-graph-inline-alert" role="alert">
          <span>Unable to refresh entity graph: {error}</span>
          <button type="button" className="cyber-btn-secondary" onClick={refresh}>
            Retry
          </button>
        </div>
      ) : null}

      {phase === 'loading' ? (
        <div className="entity-graph-loading" aria-busy="true">
          <div className="skeleton-box entity-graph-skeleton-canvas" />
          <div className="skeleton-box entity-graph-skeleton-panel" />
        </div>
      ) : null}

      {phase === 'error' ? (
        <div className="permet-alert-box" role="alert">
          <h3>Unable to reach entity graph</h3>
          <p>{error ?? 'Unknown error'}</p>
          <button type="button" className="cyber-btn-secondary" onClick={refresh}>
            Retry
          </button>
        </div>
      ) : null}

      {phase === 'empty' ? (
        <div className="empty-state-box">
          <div className="empty-state-title">
            {allEntities.length === 0 ? 'No entities in memory graph yet' : 'No entities match your filters'}
          </div>
          <div className="empty-state-hint">
            {allEntities.length === 0
              ? 'Entities and relationships will appear here as memory extracts them.'
              : 'Try clearing your search query or selecting ALL entity kinds.'}
          </div>
        </div>
      ) : null}

      {phase === 'ready' ? (
        <div className="entity-graph-workspace">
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
