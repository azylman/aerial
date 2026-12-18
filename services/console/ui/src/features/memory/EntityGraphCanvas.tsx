import { type KeyboardEvent, memo, type PointerEvent, useCallback, useEffect, useRef, useState } from 'react';
import {
  type EntityGraphLayout,
  type EntityNeighborhood,
  normalizeEntityKind,
} from './graphLayout';

const MIN_ZOOM = 0.05;
const MAX_ZOOM = 2.5;
const ZOOM_STEP = 1.2;

function clampZoom(z: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z));
}

interface ViewportTransform {
  readonly x: number;
  readonly y: number;
  readonly scale: number;
}

const DEFAULT_VIEWPORT: ViewportTransform = { x: 24, y: 24, scale: 1 };

export interface EntityGraphCanvasProps {
  readonly layout: EntityGraphLayout;
  readonly selectedId: number | null;
  readonly neighborhood: EntityNeighborhood;
  readonly focusRequest: { readonly id: number; readonly nonce: number } | null;
  readonly onSelectEntity: (id: number) => void;
}

function kindClassName(kind: string): string {
  const k = normalizeEntityKind(kind);
  switch (k) {
    case 'person':
    case 'family':
    case 'doctor':
    case 'teacher':
    case 'pet':
    case 'place':
    case 'org':
      return `kind-${k}`;
    default:
      return 'kind-other';
  }
}

function truncateLabel(text: string, maxLen: number): string {
  if (text.length <= maxLen) return text;
  return `${text.slice(0, maxLen - 1)}\u2026`;
}

export const EntityGraphCanvas = memo(function EntityGraphCanvas({
  layout,
  selectedId,
  neighborhood,
  focusRequest,
  onSelectEntity,
}: EntityGraphCanvasProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    originX: number;
    originY: number;
    moved: boolean;
  } | null>(null);

  const [viewport, setViewport] = useState<ViewportTransform>(DEFAULT_VIEWPORT);
  const [dragging, setDragging] = useState(false);

  const computeFitViewport = useCallback((): ViewportTransform => {
    const el = containerRef.current;
    const rect = el?.getBoundingClientRect();
    const cw = rect && rect.width > 0 ? rect.width : 800;
    const ch = rect && rect.height > 0 ? rect.height : 520;
    const scale = clampZoom(Math.min((cw - 48) / Math.max(layout.width, 1), (ch - 48) / Math.max(layout.height, 1), 1));
    return {
      x: (cw - layout.width * scale) / 2,
      y: (ch - layout.height * scale) / 2,
      scale,
    };
  }, [layout.width, layout.height]);

  const handleResetFit = useCallback(() => {
    setViewport(computeFitViewport());
  }, [computeFitViewport]);

  // Fit the full graph in view on initial mount and whenever the filtered layout changes.
  useEffect(() => {
    setViewport(computeFitViewport());
  }, [layout, computeFitViewport]);

  const handleZoomIn = useCallback(() => {
    setViewport((prev) => {
      const nextScale = clampZoom(prev.scale * ZOOM_STEP);
      return { ...prev, scale: nextScale };
    });
  }, []);

  const handleZoomOut = useCallback(() => {
    setViewport((prev) => {
      const nextScale = clampZoom(prev.scale / ZOOM_STEP);
      return { ...prev, scale: nextScale };
    });
  }, []);

  // Center the requested node when navigating via inspector neighbor links.
  useEffect(() => {
    if (focusRequest === null) return;
    const target = layout.nodes.find((n) => n.entity.id === focusRequest.id);
    if (target === undefined) return;
    const el = containerRef.current;
    const rect = el?.getBoundingClientRect();
    const cw = rect && rect.width > 0 ? rect.width : 800;
    const ch = rect && rect.height > 0 ? rect.height : 520;
    const centerX = target.x + target.width / 2;
    const centerY = target.y + target.height / 2;
    setViewport((prev) => ({
      scale: prev.scale,
      x: cw / 2 - centerX * prev.scale,
      y: ch / 2 - centerY * prev.scale,
    }));
  }, [focusRequest, layout.nodes]);

  const handlePointerDown = useCallback(
    (e: PointerEvent<HTMLDivElement>) => {
      if (e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-entity-node="true"]') || target?.closest('[role="toolbar"]')) {
        return;
      }
      e.currentTarget.setPointerCapture(e.pointerId);
      dragRef.current = {
        pointerId: e.pointerId,
        startX: e.clientX,
        startY: e.clientY,
        originX: viewport.x,
        originY: viewport.y,
        moved: false,
      };
      setDragging(true);
    },
    [viewport.x, viewport.y],
  );

  const handlePointerMove = useCallback((e: PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (drag === null || drag.pointerId !== e.pointerId) return;
    const dx = e.clientX - drag.startX;
    const dy = e.clientY - drag.startY;
    setViewport((prev) => ({
      ...prev,
      x: drag.originX + dx,
      y: drag.originY + dy,
    }));
  }, []);

  const handlePointerUp = useCallback((e: PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (drag === null || drag.pointerId !== e.pointerId) return;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    dragRef.current = null;
    setDragging(false);
  }, []);

  useEffect(() => {
    const el = containerRef.current;
    if (el === null) return;
    const onWheel = (e: WheelEvent): void => {
      e.preventDefault();
      const factor = e.deltaY < 0 ? 1.1 : 1 / 1.1;
      setViewport((prev) => ({
        ...prev,
        scale: clampZoom(prev.scale * factor),
      }));
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', onWheel);
    };
  }, []);

  const handleNodeKeyDown = useCallback(
    (id: number, e: KeyboardEvent<SVGGElement>) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        onSelectEntity(id);
      }
    },
    [onSelectEntity],
  );

  const hasSelection = selectedId !== null;
  const zoomPercent = Math.round(viewport.scale * 100);

  return (
    <div
      ref={containerRef}
      className={dragging ? 'entity-graph-canvas-wrap dragging' : 'entity-graph-canvas-wrap'}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerUp}
    >
      <div className="entity-graph-zoom-toolbar" role="toolbar" aria-label="Graph zoom controls">
        <button
          type="button"
          className="entity-graph-zoom-btn"
          aria-label="Zoom in"
          onClick={handleZoomIn}
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M12 5v14M5 12h14" />
          </svg>
        </button>
        <button
          type="button"
          className="entity-graph-zoom-btn"
          aria-label="Zoom out"
          onClick={handleZoomOut}
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M5 12h14" />
          </svg>
        </button>
        <button
          type="button"
          className="entity-graph-zoom-btn"
          aria-label="Reset fit"
          onClick={handleResetFit}
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />
          </svg>
        </button>
        <span className="entity-graph-zoom-readout" aria-live="polite">
          {zoomPercent}%
        </span>
      </div>

      <svg
        className="entity-graph-svg"
        role="img"
        aria-label={`Entity relationship graph with ${layout.nodes.length} entities and ${layout.edges.length} relationships`}
      >
        <title>Entity relationship graph</title>
        <defs>
          <marker
            id="entity-arrow"
            viewBox="0 0 10 10"
            refX="9"
            refY="5"
            markerWidth="6"
            markerHeight="6"
            orient="auto-start-reverse"
          >
            <path d="M 0 1 L 10 5 L 0 9 z" className="entity-edge-arrow" />
          </marker>
          <marker
            id="entity-arrow-active"
            viewBox="0 0 10 10"
            refX="9"
            refY="5"
            markerWidth="6"
            markerHeight="6"
            orient="auto-start-reverse"
          >
            <path d="M 0 1 L 10 5 L 0 9 z" className="entity-edge-arrow active" />
          </marker>
        </defs>

        <g transform={`translate(${viewport.x.toFixed(1)}, ${viewport.y.toFixed(1)}) scale(${viewport.scale.toFixed(3)})`}>
          <g className="entity-graph-edges">
            {layout.edges.map(({ edge, path, labelX, labelY }) => {
              const isHighlighted = hasSelection && neighborhood.edgeIds.has(edge.id);
              const isDimmed = hasSelection && !isHighlighted;
              const edgeClass = isHighlighted
                ? 'entity-edge highlighted'
                : isDimmed
                  ? 'entity-edge dimmed'
                  : 'entity-edge';
              return (
                <g key={edge.id} className={edgeClass}>
                  <path
                    d={path}
                    className="entity-edge-path"
                    markerEnd={isHighlighted ? 'url(#entity-arrow-active)' : 'url(#entity-arrow)'}
                  />
                  <text
                    x={labelX}
                    y={labelY - 6}
                    textAnchor="middle"
                    className="entity-edge-label"
                  >
                    {truncateLabel(edge.relation, 20)}
                  </text>
                </g>
              );
            })}
          </g>

          <g className="entity-graph-nodes">
            {layout.nodes.map(({ entity, x, y, width, height }) => {
              const isSelected = entity.id === selectedId;
              const isNeighbor = hasSelection && !isSelected && neighborhood.nodeIds.has(entity.id);
              const isDimmed = hasSelection && !isSelected && !isNeighbor;
              const stateClass = isSelected
                ? 'selected'
                : isNeighbor
                  ? 'neighbor'
                  : isDimmed
                    ? 'dimmed'
                    : '';
              return (
                <g
                  key={entity.id}
                  data-entity-node="true"
                  data-entity-id={entity.id}
                  className={`entity-node ${kindClassName(entity.kind)} ${stateClass}`.trim()}
                  transform={`translate(${x.toFixed(1)}, ${y.toFixed(1)})`}
                  role="button"
                  tabIndex={0}
                  aria-pressed={isSelected}
                  aria-label={`${entity.canonical_name} (${entity.kind})`}
                  onClick={() => onSelectEntity(entity.id)}
                  onKeyDown={(e) => handleNodeKeyDown(entity.id, e)}
                >
                  <rect width={width} height={height} rx={10} ry={10} className="entity-node-rect" />
                  <rect width={5} height={height - 16} x={8} y={8} rx={2.5} className="entity-node-accent" />
                  <text x={22} y={27} className="entity-node-title">
                    {truncateLabel(entity.canonical_name, 20)}
                  </text>
                  <text x={22} y={46} className="entity-node-meta">
                    {entity.kind.toUpperCase()} · {entity.facts.length} {entity.facts.length === 1 ? 'FACT' : 'FACTS'}
                  </text>
                </g>
              );
            })}
          </g>
        </g>
      </svg>
    </div>
  );
});
