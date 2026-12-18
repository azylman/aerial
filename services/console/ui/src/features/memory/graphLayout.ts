import { Graph, layout as dagreLayout } from '@dagrejs/dagre';
import type { EntityGraphEdge, EntityGraphNode } from '../../api/types';

export const ENTITY_KINDS = ['ALL', 'person', 'family', 'doctor', 'teacher', 'pet', 'place', 'org', 'agent'] as const;
export type EntityKindFilter = (typeof ENTITY_KINDS)[number];

export const NODE_WIDTH = 188;
export const NODE_HEIGHT = 64;

export interface PositionedEntityNode {
  readonly entity: EntityGraphNode;
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

export interface PositionedEntityEdge {
  readonly id: string;
  readonly sourceEntityId: number;
  readonly targetEntityId: number;
  readonly edges: readonly EntityGraphEdge[];
  readonly edgeIds: readonly number[];
  readonly bidirectional: boolean;
  readonly label: string;
  readonly path: string;
  readonly labelX: number;
  readonly labelY: number;
}

export interface EntityGraphLayout {
  readonly nodes: readonly PositionedEntityNode[];
  readonly edges: readonly PositionedEntityEdge[];
  readonly width: number;
  readonly height: number;
}

export interface EntityNeighborhood {
  readonly nodeIds: ReadonlySet<number>;
  readonly edgeIds: ReadonlySet<number>;
  readonly outgoing: readonly EntityGraphEdge[];
  readonly incoming: readonly EntityGraphEdge[];
}

export function normalizeEntityKind(kind: string): string {
  return kind.trim().toLowerCase() || 'other';
}

export function entityKindCounts(entities: readonly EntityGraphNode[]): Readonly<Record<EntityKindFilter, number>> {
  const counts: Record<EntityKindFilter, number> = {
    ALL: entities.length,
    person: 0,
    family: 0,
    doctor: 0,
    teacher: 0,
    pet: 0,
    place: 0,
    org: 0,
    agent: 0,
  };
  for (const entity of entities) {
    const k = normalizeEntityKind(entity.kind);
    if (
      k === 'person' ||
      k === 'family' ||
      k === 'doctor' ||
      k === 'teacher' ||
      k === 'pet' ||
      k === 'place' ||
      k === 'org' ||
      k === 'agent'
    ) {
      counts[k] += 1;
    }
  }
  return counts;
}

function entityMatchesQuery(entity: EntityGraphNode, query: string): boolean {
  if (query === '') return true;
  if (entity.canonical_name.toLowerCase().includes(query)) return true;
  if (entity.kind.toLowerCase().includes(query)) return true;
  if (entity.summary.toLowerCase().includes(query)) return true;
  for (const alias of entity.aliases) {
    if (alias.toLowerCase().includes(query)) return true;
  }
  for (const fact of entity.facts) {
    if (fact.fact_text.toLowerCase().includes(query)) return true;
  }
  return false;
}

export function filterEntityGraph(
  entities: readonly EntityGraphNode[],
  edges: readonly EntityGraphEdge[],
  kind: EntityKindFilter,
  rawQuery: string,
): { readonly entities: readonly EntityGraphNode[]; readonly edges: readonly EntityGraphEdge[] } {
  const query = rawQuery.trim().toLowerCase();
  if (kind === 'ALL' && query === '') {
    return { entities, edges };
  }
  const filteredEntities = entities.filter((entity) => {
    const matchesKind = kind === 'ALL' || normalizeEntityKind(entity.kind) === kind;
    return matchesKind && entityMatchesQuery(entity, query);
  });
  const visibleIds = new Set<number>(filteredEntities.map((e) => e.id));
  const filteredEdges = edges.filter(
    (edge) => visibleIds.has(edge.source_entity_id) && visibleIds.has(edge.target_entity_id),
  );
  return { entities: filteredEntities, edges: filteredEdges };
}

function buildEdgePath(points: readonly { readonly x: number; readonly y: number }[]): {
  readonly path: string;
  readonly labelX: number;
  readonly labelY: number;
} {
  const first = points[0];
  if (first === undefined) {
    return { path: '', labelX: 0, labelY: 0 };
  }
  let d = `M ${first.x.toFixed(1)} ${first.y.toFixed(1)}`;
  for (let i = 1; i < points.length; i += 1) {
    const pt = points[i]!;
    d += ` L ${pt.x.toFixed(1)} ${pt.y.toFixed(1)}`;
  }
  const mid = points[Math.floor(points.length / 2)]!;
  return { path: d, labelX: mid.x, labelY: mid.y };
}

export function selectDefaultHubEntity(
  entities: readonly EntityGraphNode[],
  edges: readonly EntityGraphEdge[],
): number | null {
  if (entities.length === 0) {
    return null;
  }

  const degree = new Map<number, number>();
  for (const entity of entities) {
    degree.set(entity.id, 0);
  }
  for (const edge of edges) {
    if (degree.has(edge.source_entity_id) && degree.has(edge.target_entity_id)) {
      degree.set(edge.source_entity_id, degree.get(edge.source_entity_id)! + 1);
      degree.set(edge.target_entity_id, degree.get(edge.target_entity_id)! + 1);
    }
  }

  let best = entities[0]!;
  let bestDegree = degree.get(best.id)!;
  for (let i = 1; i < entities.length; i += 1) {
    const candidate = entities[i]!;
    const candidateDegree = degree.get(candidate.id)!;
    if (
      candidateDegree > bestDegree ||
      (candidateDegree === bestDegree && candidate.facts.length > best.facts.length) ||
      (candidateDegree === bestDegree &&
        candidate.facts.length === best.facts.length &&
        candidate.id < best.id)
    ) {
      best = candidate;
      bestDegree = candidateDegree;
    }
  }
  return best.id;
}

const MAX_DAGRE_NODES = 24;
const RING_RADIUS_STEP = 215;
const SUBRING_RADIUS_STEP = 165;
const SINGLE_RING_MAX_NODES = 12;
const GRID_COL_GAP = 24;
const GRID_ROW_GAP = 20;
const COMPONENT_GAP = 64;
const LAYOUT_MARGIN = 40;
const ARROW_CLEARANCE = 4;

interface CollapsedEdgeGroup {
  readonly id: string;
  readonly sourceEntityId: number;
  readonly targetEntityId: number;
  readonly edges: readonly EntityGraphEdge[];
  readonly edgeIds: readonly number[];
  readonly bidirectional: boolean;
  readonly label: string;
}

interface ComponentLayout {
  readonly nodes: readonly PositionedEntityNode[];
  readonly edges: readonly PositionedEntityEdge[];
  readonly width: number;
  readonly height: number;
}

function collapseParallelEdges(validEdges: readonly EntityGraphEdge[]): readonly CollapsedEdgeGroup[] {
  const groups = new Map<string, EntityGraphEdge[]>();
  for (const edge of validEdges) {
    const minId = Math.min(edge.source_entity_id, edge.target_entity_id);
    const maxId = Math.max(edge.source_entity_id, edge.target_entity_id);
    const key = `${minId}-${maxId}`;
    const list = groups.get(key);
    if (list !== undefined) {
      list.push(edge);
    } else {
      groups.set(key, [edge]);
    }
  }

  const collapsed: CollapsedEdgeGroup[] = [];
  for (const [key, list] of groups.entries()) {
    const primary = list[0]!;
    const sourceEntityId = primary.source_entity_id;
    const targetEntityId = primary.target_entity_id;
    let hasForward = false;
    let hasReverse = false;
    for (const e of list) {
      if (e.source_entity_id === sourceEntityId && e.target_entity_id === targetEntityId) {
        hasForward = true;
      } else if (e.source_entity_id === targetEntityId && e.target_entity_id === sourceEntityId) {
        hasReverse = true;
      }
    }
    const bidirectional = sourceEntityId !== targetEntityId && hasForward && hasReverse;
    const label = list.length === 1 ? primary.relation : `${primary.relation} (+${list.length - 1})`;
    collapsed.push({
      id: key,
      sourceEntityId,
      targetEntityId,
      edges: list,
      edgeIds: list.map((e) => e.id),
      bidirectional,
      label,
    });
  }

  collapsed.sort((a, b) => a.edgeIds[0]! - b.edgeIds[0]!);
  return collapsed;
}

function clipSegmentToNodeRects(
  sx: number,
  sy: number,
  tx: number,
  ty: number,
): { readonly path: string; readonly labelX: number; readonly labelY: number } {
  const dx = tx - sx;
  const dy = ty - sy;
  if (dx === 0 && dy === 0) {
    return { path: `M ${sx.toFixed(1)} ${sy.toFixed(1)}`, labelX: sx, labelY: sy };
  }
  const halfW = NODE_WIDTH / 2 + ARROW_CLEARANCE;
  const halfH = NODE_HEIGHT / 2 + ARROW_CLEARANCE;
  const denom = Math.max(Math.abs(dx) / halfW, Math.abs(dy) / halfH);
  const t = Math.min(1 / denom, 0.45);
  const x1 = sx + dx * t;
  const y1 = sy + dy * t;
  const x2 = tx - dx * t;
  const y2 = ty - dy * t;
  return {
    path: `M ${x1.toFixed(1)} ${y1.toFixed(1)} L ${x2.toFixed(1)} ${y2.toFixed(1)}`,
    labelX: (x1 + x2) / 2,
    labelY: (y1 + y2) / 2,
  };
}

function layoutDagreComponent(
  compNodes: readonly EntityGraphNode[],
  compEdges: readonly CollapsedEdgeGroup[],
): ComponentLayout {
  const g = new Graph({ multigraph: true, compound: false });
  g.setGraph({
    rankdir: 'LR',
    nodesep: 36,
    ranksep: 96,
    edgesep: 24,
    marginx: 0,
    marginy: 0,
  });
  g.setDefaultEdgeLabel(() => ({}));

  for (const entity of compNodes) {
    g.setNode(String(entity.id), { width: NODE_WIDTH, height: NODE_HEIGHT });
  }
  for (const edge of compEdges) {
    g.setEdge(
      String(edge.sourceEntityId),
      String(edge.targetEntityId),
      { width: 64, height: 20 },
      edge.id,
    );
  }

  dagreLayout(g);

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  const rawNodes: { readonly entity: EntityGraphNode; readonly x: number; readonly y: number }[] = [];

  for (const entity of compNodes) {
    const pos = g.node(String(entity.id)) as { x: number; y: number };
    const x = pos.x - NODE_WIDTH / 2;
    const y = pos.y - NODE_HEIGHT / 2;
    minX = Math.min(minX, x);
    minY = Math.min(minY, y);
    maxX = Math.max(maxX, x + NODE_WIDTH);
    maxY = Math.max(maxY, y + NODE_HEIGHT);
    rawNodes.push({ entity, x, y });
  }

  const positionedNodes: PositionedEntityNode[] = rawNodes.map(({ entity, x, y }) => ({
    entity,
    x: x - minX,
    y: y - minY,
    width: NODE_WIDTH,
    height: NODE_HEIGHT,
  }));

  const positionedEdges: PositionedEntityEdge[] = compEdges.map((ce) => {
    const edgeData = g.edge(String(ce.sourceEntityId), String(ce.targetEntityId), ce.id) as {
      points: readonly { readonly x: number; readonly y: number }[];
    };
    const shiftedPoints = edgeData.points.map((pt) => ({ x: pt.x - minX, y: pt.y - minY }));
    const { path, labelX, labelY } = buildEdgePath(shiftedPoints);
    return {
      id: ce.id,
      sourceEntityId: ce.sourceEntityId,
      targetEntityId: ce.targetEntityId,
      edges: ce.edges,
      edgeIds: ce.edgeIds,
      bidirectional: ce.bidirectional,
      label: ce.label,
      path,
      labelX,
      labelY,
    };
  });

  return {
    nodes: positionedNodes,
    edges: positionedEdges,
    width: Math.max(maxX - minX, NODE_WIDTH),
    height: Math.max(maxY - minY, NODE_HEIGHT),
  };
}

function layoutRadialBfsComponent(
  compNodes: readonly EntityGraphNode[],
  compRawEdges: readonly EntityGraphEdge[],
  compCollapsedEdges: readonly CollapsedEdgeGroup[],
): ComponentLayout {
  const rootId = selectDefaultHubEntity(compNodes, compRawEdges)!;

  const degree = new Map<number, number>();
  const adj = new Map<number, Set<number>>();
  for (const entity of compNodes) {
    degree.set(entity.id, 0);
    adj.set(entity.id, new Set<number>());
  }
  for (const edge of compRawEdges) {
    degree.set(edge.source_entity_id, degree.get(edge.source_entity_id)! + 1);
    degree.set(edge.target_entity_id, degree.get(edge.target_entity_id)! + 1);
  }
  for (const ce of compCollapsedEdges) {
    if (ce.sourceEntityId !== ce.targetEntityId) {
      adj.get(ce.sourceEntityId)!.add(ce.targetEntityId);
      adj.get(ce.targetEntityId)!.add(ce.sourceEntityId);
    }
  }

  // BFS spanning tree rooted at rootId.
  const depth = new Map<number, number>([[rootId, 0]]);
  const children = new Map<number, number[]>();
  for (const entity of compNodes) {
    children.set(entity.id, []);
  }
  const queue: number[] = [rootId];
  const bfsOrder: number[] = [];
  while (queue.length > 0) {
    const curr = queue.shift()!;
    bfsOrder.push(curr);
    const currDepth = depth.get(curr)!;
    const neighbors = [...adj.get(curr)!].sort(
      (a, b) => degree.get(b)! - degree.get(a)! || a - b,
    );
    for (const next of neighbors) {
      if (!depth.has(next)) {
        depth.set(next, currDepth + 1);
        children.get(curr)!.push(next);
        queue.push(next);
      }
    }
  }

  // Compute subtree sizes bottom-up.
  const subtreeSize = new Map<number, number>();
  for (let i = bfsOrder.length - 1; i >= 0; i -= 1) {
    const id = bfsOrder[i]!;
    let size = 1;
    for (const child of children.get(id)!) {
      size += subtreeSize.get(child)!;
    }
    subtreeSize.set(id, size);
  }

  // Sort children by subtree size desc, degree desc, id asc.
  for (const childList of children.values()) {
    childList.sort(
      (a, b) =>
        subtreeSize.get(b)! - subtreeSize.get(a)! ||
        degree.get(b)! - degree.get(a)! ||
        a - b,
    );
  }

  // Assign angular sectors to each node in the BFS tree.
  const nodeAngle = new Map<number, number>([[rootId, 0]]);
  const assignSectors = (id: number, startAngle: number, endAngle: number): void => {
    const childList = children.get(id)!;
    if (childList.length === 0) return;
    let totalWeight = 0;
    for (const c of childList) {
      totalWeight += subtreeSize.get(c)!;
    }
    const span = endAngle - startAngle;
    let cursor = startAngle;
    for (const c of childList) {
      const slice = (span * subtreeSize.get(c)!) / totalWeight;
      nodeAngle.set(c, cursor + slice / 2);
      assignSectors(c, cursor, cursor + slice);
      cursor += slice;
    }
  };
  assignSectors(rootId, -Math.PI / 2, 1.5 * Math.PI);

  // Group nodes by BFS depth (ring).
  const rings = new Map<number, number[]>();
  let maxDepth = 0;
  for (const id of bfsOrder) {
    const d = depth.get(id)!;
    maxDepth = Math.max(maxDepth, d);
    const ring = rings.get(d);
    if (ring !== undefined) {
      ring.push(id);
    } else {
      rings.set(d, [id]);
    }
  }

  const rawCenters = new Map<number, { readonly x: number; readonly y: number }>();
  rawCenters.set(rootId, { x: 0, y: 0 });

  let prevRadius = 0;
  const padX = NODE_WIDTH + 16;
  const padY = NODE_HEIGHT + 16;

  for (let d = 1; d <= maxDepth; d += 1) {
    const ringNodes = rings.get(d)!;
    ringNodes.sort((a, b) => nodeAngle.get(a)! - nodeAngle.get(b)!);

    const numSubRings =
      ringNodes.length <= SINGLE_RING_MAX_NODES
        ? 1
        : ringNodes.length <= 24
          ? 2
          : ringNodes.length <= 42
            ? 3
            : Math.max(4, Math.ceil(ringNodes.length / 14));

    let baseRadius = prevRadius + RING_RADIUS_STEP;
    let subRingStep = SUBRING_RADIUS_STEP;

    // Assign angularly adjacent nodes to alternating sub-rings while preserving BFS sector angles.
    const nodeSubRing = ringNodes.map((_, idx) => idx % numSubRings);
    const nodeAngles = ringNodes.map((id) => nodeAngle.get(id)!);

    // Resolve all same-sub-ring and cross-sub-ring overlaps within this depth band.
    for (let attempt = 0; attempt < 200; attempt += 1) {
      let hasSameSubRingOverlap = false;
      let hasCrossSubRingOverlap = false;

      for (let i = 0; i < ringNodes.length; i += 1) {
        const subI = nodeSubRing[i]!;
        const rI = baseRadius + subI * subRingStep;
        const aI = nodeAngles[i]!;
        const ax = Math.cos(aI) * rI;
        const ay = Math.sin(aI) * rI;

        for (let j = i + 1; j < ringNodes.length; j += 1) {
          const subJ = nodeSubRing[j]!;
          const rJ = baseRadius + subJ * subRingStep;
          const aJ = nodeAngles[j]!;
          const bx = Math.cos(aJ) * rJ;
          const by = Math.sin(aJ) * rJ;

          if (Math.abs(ax - bx) < padX && Math.abs(ay - by) < padY) {
            if (subI === subJ) {
              hasSameSubRingOverlap = true;
            } else {
              hasCrossSubRingOverlap = true;
            }
          }
        }
        if (hasSameSubRingOverlap && hasCrossSubRingOverlap) break;
      }

      if (!hasSameSubRingOverlap && !hasCrossSubRingOverlap) break;
      if (hasSameSubRingOverlap) {
        baseRadius += 24;
      }
      if (hasCrossSubRingOverlap) {
        subRingStep += 16;
      }
    }

    for (let i = 0; i < ringNodes.length; i += 1) {
      const id = ringNodes[i]!;
      const r = baseRadius + nodeSubRing[i]! * subRingStep;
      const angle = nodeAngles[i]!;
      rawCenters.set(id, {
        x: Math.cos(angle) * r,
        y: Math.sin(angle) * r,
      });
    }
    prevRadius = baseRadius + (numSubRings - 1) * subRingStep;
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const pos of rawCenters.values()) {
    minX = Math.min(minX, pos.x - NODE_WIDTH / 2);
    minY = Math.min(minY, pos.y - NODE_HEIGHT / 2);
    maxX = Math.max(maxX, pos.x + NODE_WIDTH / 2);
    maxY = Math.max(maxY, pos.y + NODE_HEIGHT / 2);
  }

  const nodeCenters = new Map<number, { readonly cx: number; readonly cy: number }>();
  const positionedNodes: PositionedEntityNode[] = compNodes.map((entity) => {
    const raw = rawCenters.get(entity.id)!;
    const cx = raw.x - minX;
    const cy = raw.y - minY;
    nodeCenters.set(entity.id, { cx, cy });
    return {
      entity,
      x: cx - NODE_WIDTH / 2,
      y: cy - NODE_HEIGHT / 2,
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
    };
  });

  const positionedEdges: PositionedEntityEdge[] = compCollapsedEdges.map((ce) => {
    const src = nodeCenters.get(ce.sourceEntityId)!;
    const dst = nodeCenters.get(ce.targetEntityId)!;
    const { path, labelX, labelY } = clipSegmentToNodeRects(src.cx, src.cy, dst.cx, dst.cy);
    return {
      id: ce.id,
      sourceEntityId: ce.sourceEntityId,
      targetEntityId: ce.targetEntityId,
      edges: ce.edges,
      edgeIds: ce.edgeIds,
      bidirectional: ce.bidirectional,
      label: ce.label,
      path,
      labelX,
      labelY,
    };
  });

  return {
    nodes: positionedNodes,
    edges: positionedEdges,
    width: Math.max(maxX - minX, NODE_WIDTH),
    height: Math.max(maxY - minY, NODE_HEIGHT),
  };
}

function shiftSvgPath(path: string, dx: number, dy: number): string {
  return path.replace(
    /([ML])\s*([-\d.]+)\s+([-\d.]+)/g,
    (_, cmd: string, xStr: string, yStr: string) =>
      `${cmd} ${(Number.parseFloat(xStr) + dx).toFixed(1)} ${(Number.parseFloat(yStr) + dy).toFixed(1)}`,
  );
}

/**
 * Deterministic component-aware layout for entities and edges.
 * Partitions into connected components, collapses parallel edges, lays out small components
 * with dagre and large hub-heavy components with a BFS-tree radial layout, then packs all
 * components and isolated singletons into a non-overlapping 2D canvas.
 */
export function computeEntityGraphLayout(
  entities: readonly EntityGraphNode[],
  edges: readonly EntityGraphEdge[],
): EntityGraphLayout {
  if (entities.length === 0) {
    return { nodes: [], edges: [], width: 0, height: 0 };
  }

  const sortedEntities = [...entities].sort((a, b) => a.id - b.id);
  const sortedEdges = [...edges].sort((a, b) => a.id - b.id);

  const entityMap = new Map<number, EntityGraphNode>();
  for (const entity of sortedEntities) {
    entityMap.set(entity.id, entity);
  }

  const validEdges: EntityGraphEdge[] = [];
  for (const edge of sortedEdges) {
    if (entityMap.has(edge.source_entity_id) && entityMap.has(edge.target_entity_id)) {
      validEdges.push(edge);
    }
  }

  const collapsedEdges = collapseParallelEdges(validEdges);

  // Partition into connected components via undirected adjacency.
  const adj = new Map<number, number[]>();
  for (const entity of sortedEntities) {
    adj.set(entity.id, []);
  }
  for (const ce of collapsedEdges) {
    if (ce.sourceEntityId !== ce.targetEntityId) {
      adj.get(ce.sourceEntityId)!.push(ce.targetEntityId);
      adj.get(ce.targetEntityId)!.push(ce.sourceEntityId);
    }
  }

  const visited = new Set<number>();
  const multiComponents: EntityGraphNode[][] = [];
  const singletons: EntityGraphNode[] = [];

  for (const entity of sortedEntities) {
    if (visited.has(entity.id)) continue;
    const compIds: number[] = [];
    const queue: number[] = [entity.id];
    visited.add(entity.id);
    while (queue.length > 0) {
      const curr = queue.shift()!;
      compIds.push(curr);
      for (const next of adj.get(curr)!) {
        if (!visited.has(next)) {
          visited.add(next);
          queue.push(next);
        }
      }
    }
    compIds.sort((a, b) => a - b);
    const compNodes = compIds.map((id) => entityMap.get(id)!);
    if (compNodes.length === 1) {
      singletons.push(compNodes[0]!);
    } else {
      multiComponents.push(compNodes);
    }
  }

  // Sort multi-node components by size descending, tie-break by lowest entity id ascending.
  multiComponents.sort((a, b) => b.length - a.length || a[0]!.id - b[0]!.id);

  // Lay out each multi-node component.
  const compLayouts: ComponentLayout[] = multiComponents.map((compNodes) => {
    const compIdSet = new Set<number>(compNodes.map((n) => n.id));
    const compCollapsed = collapsedEdges.filter((ce) => compIdSet.has(ce.sourceEntityId));
    if (compNodes.length <= MAX_DAGRE_NODES) {
      return layoutDagreComponent(compNodes, compCollapsed);
    }
    const compRaw = validEdges.filter((e) => compIdSet.has(e.source_entity_id));
    return layoutRadialBfsComponent(compNodes, compRaw, compCollapsed);
  });

  // Pack multi-node components into rows targeting a balanced aspect ratio.
  let totalArea = 0;
  let maxCompWidth = 0;
  for (const cl of compLayouts) {
    totalArea += (cl.width + COMPONENT_GAP) * (cl.height + COMPONENT_GAP);
    maxCompWidth = Math.max(maxCompWidth, cl.width);
  }
  const targetRowWidth = Math.max(maxCompWidth, Math.sqrt(totalArea * 1.35));

  const positionedNodes: PositionedEntityNode[] = [];
  const positionedEdges: PositionedEntityEdge[] = [];

  let cursorX = 0;
  let cursorY = 0;
  let rowHeight = 0;
  let packedWidth = 0;
  let packedHeight = 0;

  for (const cl of compLayouts) {
    if (cursorX > 0 && cursorX + cl.width > targetRowWidth) {
      cursorX = 0;
      cursorY += rowHeight + COMPONENT_GAP;
      rowHeight = 0;
    }
    const ox = LAYOUT_MARGIN + cursorX;
    const oy = LAYOUT_MARGIN + cursorY;
    for (const node of cl.nodes) {
      positionedNodes.push({
        entity: node.entity,
        x: node.x + ox,
        y: node.y + oy,
        width: node.width,
        height: node.height,
      });
    }
    for (const edge of cl.edges) {
      positionedEdges.push({
        ...edge,
        path: shiftSvgPath(edge.path, ox, oy),
        labelX: edge.labelX + ox,
        labelY: edge.labelY + oy,
      });
    }
    cursorX += cl.width + COMPONENT_GAP;
    rowHeight = Math.max(rowHeight, cl.height);
    packedWidth = Math.max(packedWidth, cursorX - COMPONENT_GAP);
    packedHeight = Math.max(packedHeight, cursorY + rowHeight);
  }

  // Place isolated singletons in a compact grid below multi-node components.
  if (singletons.length > 0) {
    const cellW = NODE_WIDTH + GRID_COL_GAP;
    const cellH = NODE_HEIGHT + GRID_ROW_GAP;
    const defaultCols = Math.max(1, Math.ceil(Math.sqrt(singletons.length * 1.4)));
    const widthMatchedCols =
      packedWidth > 0 ? Math.max(1, Math.floor((packedWidth + GRID_COL_GAP) / cellW)) : defaultCols;
    const cols = Math.min(singletons.length, Math.max(defaultCols, widthMatchedCols));
    const startY = compLayouts.length > 0 ? packedHeight + COMPONENT_GAP : 0;

    for (let i = 0; i < singletons.length; i += 1) {
      const col = i % cols;
      const row = Math.floor(i / cols);
      const x = LAYOUT_MARGIN + col * cellW;
      const y = LAYOUT_MARGIN + startY + row * cellH;
      positionedNodes.push({
        entity: singletons[i]!,
        x,
        y,
        width: NODE_WIDTH,
        height: NODE_HEIGHT,
      });
    }

    const rows = Math.ceil(singletons.length / cols);
    const gridW = cols * cellW - GRID_COL_GAP;
    const gridH = rows * cellH - GRID_ROW_GAP;
    packedWidth = Math.max(packedWidth, gridW);
    packedHeight = startY + gridH;
  }

  // Deterministic node ordering by entity id ascending.
  positionedNodes.sort((a, b) => a.entity.id - b.entity.id);

  const width = Math.max(packedWidth + LAYOUT_MARGIN * 2, NODE_WIDTH + LAYOUT_MARGIN * 2);
  const height = Math.max(packedHeight + LAYOUT_MARGIN * 2, NODE_HEIGHT + LAYOUT_MARGIN * 2);
  return { nodes: positionedNodes, edges: positionedEdges, width, height };
}

export function computeNeighborhood(
  selectedId: number | null,
  edges: readonly EntityGraphEdge[],
): EntityNeighborhood {
  const nodeIds = new Set<number>();
  const edgeIds = new Set<number>();
  const outgoing: EntityGraphEdge[] = [];
  const incoming: EntityGraphEdge[] = [];

  if (selectedId === null) {
    return { nodeIds, edgeIds, outgoing, incoming };
  }

  nodeIds.add(selectedId);
  for (const edge of edges) {
    if (edge.source_entity_id === selectedId) {
      nodeIds.add(edge.target_entity_id);
      edgeIds.add(edge.id);
      outgoing.push(edge);
    }
    if (edge.target_entity_id === selectedId) {
      nodeIds.add(edge.source_entity_id);
      edgeIds.add(edge.id);
      incoming.push(edge);
    }
  }

  outgoing.sort((a, b) => a.id - b.id);
  incoming.sort((a, b) => a.id - b.id);
  return { nodeIds, edgeIds, outgoing, incoming };
}
