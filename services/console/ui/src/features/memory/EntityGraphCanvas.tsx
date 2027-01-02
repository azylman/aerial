import { Button, Card, cn, Icon, Text, Toolbar } from '@aerial/ui';
import {
  type KeyboardEvent,
  memo,
  type PointerEvent,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type EntityGraphLayout,
  type EntityNeighborhood,
  normalizeEntityKind,
} from './graphLayout';

const MIN_ZOOM = 0.05;
const MAX_ZOOM = 2.5;
const ZOOM_STEP = 1.2;
const DEFAULT_CONTAINER_WIDTH = 800;
const DEFAULT_CONTAINER_HEIGHT = 520;
const VIEWPORT_OVERSCAN_PX = 240;
const EDGE_LABEL_MIN_SCALE = 0.85;

const KIND_ACCENT_FILL_CLASS: Readonly<Record<string, string>> = {
  person: 'fill-info',
  family: 'fill-accent',
  doctor: 'fill-danger',
  teacher: 'fill-warn',
  pet: 'fill-ok',
  place: 'fill-ok',
  org: 'fill-info',
  agent: 'fill-accent',
  other: 'fill-ink-muted',
};

function clampZoom(z: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z));
}

interface ContainerSize {
  readonly cw: number;
  readonly ch: number;
}

const DEFAULT_CONTAINER_SIZE: ContainerSize = {
  cw: DEFAULT_CONTAINER_WIDTH,
  ch: DEFAULT_CONTAINER_HEIGHT,
};

interface ViewportTransform {
  readonly x: number;
  readonly y: number;
  readonly scale: number;
}

const DEFAULT_VIEWPORT: ViewportTransform = { x: 24, y: 24, scale: 1 };

export interface EntityGraphCanvasProps {
  readonly layout: EntityGraphLayout;
  readonly selectedId: number | null;
  readonly initialFocusId?: number | null;
  readonly neighborhood: EntityNeighborhood;
  readonly focusRequest: { readonly id: number; readonly nonce: number } | null;
  readonly onSelectEntity: (id: number | null) => void;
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
    case 'agent':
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
  initialFocusId,
  neighborhood,
  focusRequest,
  onSelectEntity,
}: EntityGraphCanvasProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const hasUserInteractedRef = useRef(false);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    originX: number;
    originY: number;
    moved: boolean;
  } | null>(null);

  const [viewport, setViewport] = useState<ViewportTransform>(DEFAULT_VIEWPORT);
  const [containerSize, setContainerSize] = useState<ContainerSize>(DEFAULT_CONTAINER_SIZE);
  const [dragging, setDragging] = useState(false);
  const [framed, setFramed] = useState(false);

  const getContainerSize = useCallback((): ContainerSize => {
    const el = containerRef.current;
    const rect = el?.getBoundingClientRect();
    return {
      cw: rect && rect.width > 0 ? rect.width : DEFAULT_CONTAINER_WIDTH,
      ch: rect && rect.height > 0 ? rect.height : DEFAULT_CONTAINER_HEIGHT,
    };
  }, []);

  const syncContainerSize = useCallback((): void => {
    const next = getContainerSize();
    setContainerSize((prev) => (prev.cw === next.cw && prev.ch === next.ch ? prev : next));
  }, [getContainerSize]);

  const computeFitViewport = useCallback((): ViewportTransform => {
    const { cw, ch } = getContainerSize();
    const scale = clampZoom(Math.min((cw - 48) / Math.max(layout.width, 1), (ch - 48) / Math.max(layout.height, 1), 1));
    return {
      x: (cw - layout.width * scale) / 2,
      y: (ch - layout.height * scale) / 2,
      scale,
    };
  }, [getContainerSize, layout.width, layout.height]);

  const computeInitialViewport = useCallback((): ViewportTransform => {
    const fit = computeFitViewport();
    if (fit.scale >= 0.45) {
      return fit;
    }
    const { cw, ch } = getContainerSize();
    const scale = 0.65;
    const focusNode =
      initialFocusId !== undefined && initialFocusId !== null
        ? layout.nodes.find((n) => n.entity.id === initialFocusId)
        : undefined;
    const centerX = focusNode !== undefined ? focusNode.x + focusNode.width / 2 : layout.width / 2;
    const centerY = focusNode !== undefined ? focusNode.y + focusNode.height / 2 : layout.height / 2;
    return {
      x: cw / 2 - centerX * scale,
      y: ch / 2 - centerY * scale,
      scale,
    };
  }, [computeFitViewport, getContainerSize, initialFocusId, layout.nodes, layout.width, layout.height]);

  const handleResetFit = useCallback(() => {
    hasUserInteractedRef.current = true;
    setViewport(computeFitViewport());
  }, [computeFitViewport]);

  // Frame the graph synchronously before paint on initial mount and whenever the filtered layout changes.
  useLayoutEffect(() => {
    hasUserInteractedRef.current = false;
    syncContainerSize();
    setViewport(computeInitialViewport());
    setFramed(true);
  }, [layout, computeInitialViewport, syncContainerSize]);

  // Track container dimensions on resize and re-apply initial framing before manual interaction.
  useEffect(() => {
    const el = containerRef.current;
    if (el === null || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      syncContainerSize();
      if (!hasUserInteractedRef.current) {
        setViewport(computeInitialViewport());
      }
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [computeInitialViewport, syncContainerSize]);

  const zoomAroundCenter = useCallback(
    (factor: number) => {
      hasUserInteractedRef.current = true;
      const { cw, ch } = getContainerSize();
      const cx = cw / 2;
      const cy = ch / 2;
      setViewport((prev) => {
        const nextScale = clampZoom(prev.scale * factor);
        if (nextScale === prev.scale) return prev;
        const ratio = nextScale / prev.scale;
        return {
          scale: nextScale,
          x: cx - (cx - prev.x) * ratio,
          y: cy - (cy - prev.y) * ratio,
        };
      });
    },
    [getContainerSize],
  );

  const handleZoomIn = useCallback(() => {
    zoomAroundCenter(ZOOM_STEP);
  }, [zoomAroundCenter]);

  const handleZoomOut = useCallback(() => {
    zoomAroundCenter(1 / ZOOM_STEP);
  }, [zoomAroundCenter]);

  const focusNodeById = useCallback(
    (nodeId: number) => {
      const target = layout.nodes.find((n) => n.entity.id === nodeId);
      if (target === undefined) return;
      hasUserInteractedRef.current = true;
      const { cw, ch } = getContainerSize();
      const centerX = target.x + target.width / 2;
      const centerY = target.y + target.height / 2;
      setViewport((prev) => {
        const nextScale = prev.scale < 0.65 ? 0.75 : prev.scale;
        return {
          scale: nextScale,
          x: cw / 2 - centerX * nextScale,
          y: ch / 2 - centerY * nextScale,
        };
      });
    },
    [layout.nodes, getContainerSize],
  );

  const handleFocusSelected = useCallback(() => {
    if (selectedId === null) return;
    focusNodeById(selectedId);
  }, [selectedId, focusNodeById]);

  // Center the requested node when navigating via inspector neighbor links.
  useEffect(() => {
    if (focusRequest === null) return;
    focusNodeById(focusRequest.id);
  }, [focusRequest, focusNodeById]);

  const handlePointerDown = useCallback(
    (e: PointerEvent<HTMLDivElement>) => {
      if (e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-entity-node="true"]') || target?.closest('[role="toolbar"]')) {
        return;
      }
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {
        // Synthetic or interrupted pointers may not support capture.
      }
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
    if (Math.hypot(dx, dy) > 4) {
      drag.moved = true;
    }
    hasUserInteractedRef.current = true;
    setViewport((prev) => ({
      ...prev,
      x: drag.originX + dx,
      y: drag.originY + dy,
    }));
  }, []);

  const handlePointerUp = useCallback(
    (e: PointerEvent<HTMLDivElement>) => {
      const drag = dragRef.current;
      if (drag === null || drag.pointerId !== e.pointerId) return;
      try {
        if (e.currentTarget.hasPointerCapture(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
        }
      } catch {
        // Pointer capture may already have been released.
      }
      const wasClick = !drag.moved && e.type !== 'pointercancel';
      dragRef.current = null;
      setDragging(false);
      if (wasClick && selectedId !== null) {
        onSelectEntity(null);
      }
    },
    [selectedId, onSelectEntity],
  );

  useEffect(() => {
    const el = containerRef.current;
    if (el === null) return;
    const onWheel = (e: WheelEvent): void => {
      e.preventDefault();
      const factor = e.deltaY < 0 ? 1.1 : 1 / 1.1;
      zoomAroundCenter(factor);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', onWheel);
    };
  }, [zoomAroundCenter]);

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

  const visibleBounds = useMemo(() => {
    const safeScale = Math.max(viewport.scale, MIN_ZOOM);
    const overscan = VIEWPORT_OVERSCAN_PX / Math.max(viewport.scale, 0.1);
    return {
      minX: -viewport.x / safeScale - overscan,
      minY: -viewport.y / safeScale - overscan,
      maxX: (containerSize.cw - viewport.x) / safeScale + overscan,
      maxY: (containerSize.ch - viewport.y) / safeScale + overscan,
    };
  }, [viewport.x, viewport.y, viewport.scale, containerSize.cw, containerSize.ch]);

  const visibleNodes = useMemo(() => {
    if (!framed) return [];
    const { minX, minY, maxX, maxY } = visibleBounds;
    return layout.nodes.filter(({ entity, x, y, width, height }) => {
      if (entity.id === selectedId || (hasSelection && neighborhood.nodeIds.has(entity.id))) {
        return true;
      }
      return x + width >= minX && x <= maxX && y + height >= minY && y <= maxY;
    });
  }, [framed, layout.nodes, visibleBounds, selectedId, hasSelection, neighborhood.nodeIds]);

  const visibleEdges = useMemo(() => {
    if (!framed) return [];
    const visibleNodeIds = new Set<number>(visibleNodes.map((n) => n.entity.id));
    return layout.edges.filter((edge) => {
      if (hasSelection && edge.edgeIds.some((id) => neighborhood.edgeIds.has(id))) {
        return true;
      }
      return visibleNodeIds.has(edge.sourceEntityId) || visibleNodeIds.has(edge.targetEntityId);
    });
  }, [framed, layout.edges, visibleNodes, hasSelection, neighborhood.edgeIds]);

  return (
    <Card
      variant="recessed"
      padding="none"
      ref={containerRef}
      className={cn(
        'entity-graph-canvas-wrap max-w-full select-none touch-none overscroll-contain',
        dragging ? 'dragging cursor-grabbing' : 'cursor-grab',
      )}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerUp}
    >
      <Toolbar.Root
        className="absolute top-3 right-3 z-[var(--ae-z-sticky)] max-w-[calc(100%-1.5rem)] flex-wrap gap-2"
        aria-label="Graph zoom controls"
      >
        <Toolbar.Button
          render={<Button iconOnly variant="ghost" size="md" touchTarget aria-label="Zoom in" />}
          onClick={handleZoomIn}
        >
          <Icon name="plus" size={16} />
        </Toolbar.Button>
        <Toolbar.Button
          render={<Button iconOnly variant="ghost" size="md" touchTarget aria-label="Zoom out" />}
          onClick={handleZoomOut}
        >
          <Icon name="minus" size={16} />
        </Toolbar.Button>
        <Toolbar.Button
          render={<Button iconOnly variant="ghost" size="md" touchTarget aria-label="Reset fit" />}
          onClick={handleResetFit}
        >
          <Icon name="maximize" size={16} />
        </Toolbar.Button>
        <Toolbar.Button
          render={<Button iconOnly variant="ghost" size="md" touchTarget aria-label="Focus selected entity" />}
          disabled={selectedId === null}
          focusableWhenDisabled={false}
          onClick={handleFocusSelected}
        >
          <Icon name="target" size={16} />
        </Toolbar.Button>
        <div className="min-w-12 shrink-0 px-1.5 text-right" aria-live="polite" aria-atomic="true">
          <span className="sr-only">Zoom </span>
          <Text
            as="span"
            size="xs"
            tone="muted"
            weight="bold"
            align="right"
            tabular
            className="entity-graph-zoom-readout"
          >
            {zoomPercent}%
          </Text>
        </div>
      </Toolbar.Root>

      <svg
        className="entity-graph-svg block h-full min-h-80 w-full sm:min-h-100 lg:min-h-135"
        role="group"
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
            <path d="M 0 1 L 10 5 L 0 9 z" className="entity-edge-arrow fill-ink-muted" />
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
            <path d="M 0 1 L 10 5 L 0 9 z" className="entity-edge-arrow active fill-accent" />
          </marker>
        </defs>

        {framed ? (
          <g transform={`translate(${viewport.x.toFixed(1)}, ${viewport.y.toFixed(1)}) scale(${viewport.scale.toFixed(3)})`}>
            <g className="entity-graph-edges">
              {visibleEdges.map((edge) => {
                const isHighlighted = hasSelection && edge.edgeIds.some((id) => neighborhood.edgeIds.has(id));
                const isDimmed = hasSelection && !isHighlighted;
                const edgeClass = cn(
                  'entity-edge transition-opacity ease-out motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
                  isHighlighted ? 'highlighted' : isDimmed ? 'dimmed opacity-20' : 'opacity-100',
                );
                const markerUrl = isHighlighted ? 'url(#entity-arrow-active)' : 'url(#entity-arrow)';
                return (
                  <g
                    key={edge.id}
                    className={edgeClass}
                    data-bidirectional={edge.bidirectional ? 'true' : undefined}
                    data-highlighted={isHighlighted ? 'true' : undefined}
                    data-dimmed={isDimmed ? 'true' : undefined}
                  >
                    <path
                      d={edge.path}
                      className={cn(
                        'entity-edge-path fill-none',
                        isHighlighted
                          ? 'stroke-accent stroke-2'
                          : 'stroke-ink-muted stroke-1',
                      )}
                      data-highlighted={isHighlighted ? 'true' : undefined}
                      data-dimmed={isDimmed ? 'true' : undefined}
                      markerStart={edge.bidirectional ? markerUrl : undefined}
                      markerEnd={markerUrl}
                    />
                    {isHighlighted || viewport.scale >= EDGE_LABEL_MIN_SCALE ? (
                      <text
                        x={edge.labelX}
                        y={edge.labelY - 6}
                        textAnchor="middle"
                        className={cn(
                          'entity-edge-label pointer-events-none text-xs',
                          isHighlighted ? 'fill-ink font-bold' : 'fill-ink-muted font-semibold',
                        )}
                      >
                        {truncateLabel(edge.label, 24)}
                      </text>
                    ) : null}
                  </g>
                );
              })}
            </g>

            <g className="entity-graph-nodes">
              {visibleNodes.map(({ entity, x, y, width, height }) => {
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
                const kindCls = kindClassName(entity.kind);
                const accentFillClass = KIND_ACCENT_FILL_CLASS[normalizeEntityKind(entity.kind)] ?? 'fill-ink-muted';
                const rectClass = isSelected
                  ? 'entity-node-rect fill-surface-elevated stroke-accent stroke-2'
                  : isNeighbor
                    ? 'entity-node-rect fill-surface stroke-info stroke-2 group-hover:stroke-accent group-focus-visible:stroke-accent'
                    : 'entity-node-rect fill-surface stroke-border stroke-1 group-hover:stroke-accent group-hover:stroke-2 group-focus-visible:stroke-accent group-focus-visible:stroke-2';
                return (
                  <g
                    key={entity.id}
                    data-entity-node="true"
                    data-entity-id={entity.id}
                    className={cn(
                      'entity-node group cursor-pointer outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent transition-opacity ease-out motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
                      kindCls,
                      stateClass,
                      isDimmed ? 'opacity-30' : 'opacity-100',
                    )}
                    transform={`translate(${x.toFixed(1)}, ${y.toFixed(1)})`}
                    role="button"
                    tabIndex={0}
                    aria-pressed={isSelected}
                    aria-label={`${entity.canonical_name} (${entity.kind})`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onSelectEntity(entity.id);
                    }}
                    onKeyDown={(e) => handleNodeKeyDown(entity.id, e)}
                  >
                    <rect
                      width={width}
                      height={height}
                      rx={10}
                      ry={10}
                      className={rectClass}
                    />
                    <rect
                      width={5}
                      height={height - 16}
                      x={8}
                      y={8}
                      rx={2.5}
                      className={cn('entity-node-accent', accentFillClass)}
                    />
                    <text
                      x={22}
                      y={27}
                      className="entity-node-title pointer-events-none fill-ink text-sm font-bold"
                    >
                      {truncateLabel(entity.canonical_name, 20)}
                    </text>
                    <text
                      x={22}
                      y={46}
                      className="entity-node-meta pointer-events-none fill-ink-muted text-xs font-bold tracking-wide tabular-nums"
                    >
                      {truncateLabel(entity.kind.toUpperCase(), 12)} · {entity.facts.length} {entity.facts.length === 1 ? 'FACT' : 'FACTS'}
                    </text>
                  </g>
                );
              })}
            </g>
          </g>
        ) : null}
      </svg>
    </Card>
  );
});
