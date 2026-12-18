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
  readonly edge: EntityGraphEdge;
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
const RING_RADIUS_STEP = 210;
const NODE_ARC_SPACING = 205;
const GRID_COL_GAP = 24;
const GRID_ROW_GAP = 20;
const LAYOUT_MARGIN = 40;

function computeRadialGridLayout(
  sortedEntities: readonly EntityGraphNode[],
  validEdges: readonly EntityGraphEdge[],
): EntityGraphLayout {
  const degree = new Map<number, number>();
  for (const entity of sortedEntities) {
    degree.set(entity.id, 0);
  }
  for (const edge of validEdges) {
    degree.set(edge.source_entity_id, degree.get(edge.source_entity_id)! + 1);
    degree.set(edge.target_entity_id, degree.get(edge.target_entity_id)! + 1);
  }

  const connected = sortedEntities
    .filter((e) => degree.get(e.id)! > 0)
    .sort((a, b) => degree.get(b.id)! - degree.get(a.id)! || a.id - b.id);
  const isolated = sortedEntities.filter((e) => degree.get(e.id)! === 0);

  const rawPositions = new Map<number, { readonly x: number; readonly y: number }>();

  let maxRingExtentY = 0;

  if (connected.length > 0) {
    rawPositions.set(connected[0]!.id, { x: 0, y: 0 });
    maxRingExtentY = NODE_HEIGHT / 2;

    let idx = 1;
    let ring = 1;
    while (idx < connected.length) {
      const radius = ring * RING_RADIUS_STEP;
      const capacity = Math.max(6, Math.floor((2 * Math.PI * radius) / NODE_ARC_SPACING));
      const count = Math.min(capacity, connected.length - idx);
      for (let i = 0; i < count; i += 1) {
        const angle = (2 * Math.PI * i) / count - Math.PI / 2;
        const cx = Math.cos(angle) * radius;
        const cy = Math.sin(angle) * radius;
        rawPositions.set(connected[idx + i]!.id, { x: cx, y: cy });
        maxRingExtentY = Math.max(maxRingExtentY, cy + NODE_HEIGHT / 2);
      }
      idx += count;
      ring += 1;
    }
  }

  if (isolated.length > 0) {
    const cols = Math.max(1, Math.ceil(Math.sqrt(isolated.length * 1.4)));
    const cellW = NODE_WIDTH + GRID_COL_GAP;
    const cellH = NODE_HEIGHT + GRID_ROW_GAP;
    const gridW = (Math.min(cols, isolated.length) - 1) * cellW;
    const startX = -gridW / 2;
    const startY = connected.length > 0 ? maxRingExtentY + RING_RADIUS_STEP * 0.55 + NODE_HEIGHT / 2 : 0;

    for (let i = 0; i < isolated.length; i += 1) {
      const col = i % cols;
      const row = Math.floor(i / cols);
      rawPositions.set(isolated[i]!.id, {
        x: startX + col * cellW,
        y: startY + row * cellH,
      });
    }
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;

  for (const pos of rawPositions.values()) {
    minX = Math.min(minX, pos.x - NODE_WIDTH / 2);
    minY = Math.min(minY, pos.y - NODE_HEIGHT / 2);
    maxX = Math.max(maxX, pos.x + NODE_WIDTH / 2);
    maxY = Math.max(maxY, pos.y + NODE_HEIGHT / 2);
  }

  const offsetX = LAYOUT_MARGIN - minX;
  const offsetY = LAYOUT_MARGIN - minY;

  const nodeCenters = new Map<number, { readonly cx: number; readonly cy: number }>();
  const positionedNodes: PositionedEntityNode[] = [];
  for (const entity of sortedEntities) {
    const raw = rawPositions.get(entity.id)!;
    const cx = raw.x + offsetX;
    const cy = raw.y + offsetY;
    nodeCenters.set(entity.id, { cx, cy });
    positionedNodes.push({
      entity,
      x: cx - NODE_WIDTH / 2,
      y: cy - NODE_HEIGHT / 2,
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
    });
  }

  const positionedEdges: PositionedEntityEdge[] = [];
  for (const edge of validEdges) {
    const src = nodeCenters.get(edge.source_entity_id)!;
    const dst = nodeCenters.get(edge.target_entity_id)!;
    const path = `M ${src.cx.toFixed(1)} ${src.cy.toFixed(1)} L ${dst.cx.toFixed(1)} ${dst.cy.toFixed(1)}`;
    positionedEdges.push({
      edge,
      path,
      labelX: (src.cx + dst.cx) / 2,
      labelY: (src.cy + dst.cy) / 2,
    });
  }

  const width = Math.max(maxX - minX + LAYOUT_MARGIN * 2, NODE_WIDTH + LAYOUT_MARGIN * 2);
  const height = Math.max(maxY - minY + LAYOUT_MARGIN * 2, NODE_HEIGHT + LAYOUT_MARGIN * 2);
  return { nodes: positionedNodes, edges: positionedEdges, width, height };
}

/**
 * Deterministic layout for entities and edges. Uses dagre for compact DAGs and falls back to
 * a concentric-ring + grid layout for large or hub-heavy graphs so nodes stay well-proportioned.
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

  if (sortedEntities.length > MAX_DAGRE_NODES || validEdges.length === 0) {
    return computeRadialGridLayout(sortedEntities, validEdges);
  }

  const g = new Graph({ multigraph: true, compound: false });
  g.setGraph({
    rankdir: 'LR',
    nodesep: 36,
    ranksep: 96,
    edgesep: 24,
    marginx: LAYOUT_MARGIN,
    marginy: LAYOUT_MARGIN,
  });
  g.setDefaultEdgeLabel(() => ({}));

  for (const entity of sortedEntities) {
    g.setNode(String(entity.id), { width: NODE_WIDTH, height: NODE_HEIGHT });
  }

  for (const edge of validEdges) {
    g.setEdge(
      String(edge.source_entity_id),
      String(edge.target_entity_id),
      { width: 64, height: 20 },
      String(edge.id),
    );
  }

  dagreLayout(g);

  const positionedNodes: PositionedEntityNode[] = [];
  let maxX = 0;
  let maxY = 0;

  for (const entity of sortedEntities) {
    const pos = g.node(String(entity.id)) as { x: number; y: number };
    const x = pos.x - NODE_WIDTH / 2;
    const y = pos.y - NODE_HEIGHT / 2;
    maxX = Math.max(maxX, x + NODE_WIDTH + LAYOUT_MARGIN);
    maxY = Math.max(maxY, y + NODE_HEIGHT + LAYOUT_MARGIN);
    positionedNodes.push({
      entity,
      x,
      y,
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
    });
  }

  const width = Math.max(maxX, NODE_WIDTH + LAYOUT_MARGIN * 2);
  const height = Math.max(maxY, NODE_HEIGHT + LAYOUT_MARGIN * 2);

  const positionedEdges: PositionedEntityEdge[] = [];
  for (const edge of validEdges) {
    const edgeData = g.edge(
      String(edge.source_entity_id),
      String(edge.target_entity_id),
      String(edge.id),
    ) as { points: readonly { readonly x: number; readonly y: number }[] };
    const { path, labelX, labelY } = buildEdgePath(edgeData.points);
    positionedEdges.push({ edge, path, labelX, labelY });
  }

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
