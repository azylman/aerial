import { Graph, layout as dagreLayout } from '@dagrejs/dagre';
import type { EntityGraphEdge, EntityGraphNode } from '../../api/types';

export const ENTITY_KINDS = ['ALL', 'person', 'family', 'doctor', 'teacher', 'pet', 'place', 'org'] as const;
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
  };
  for (const entity of entities) {
    const k = normalizeEntityKind(entity.kind);
    if (k === 'person' || k === 'family' || k === 'doctor' || k === 'teacher' || k === 'pet' || k === 'place' || k === 'org') {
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

/**
 * Deterministic dagre layout for entities and edges. Inputs are sorted by numeric ID before
 * inserting into the graph so identical datasets always produce identical coordinates.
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

  const g = new Graph({ multigraph: true, compound: false });
  g.setGraph({
    rankdir: 'LR',
    nodesep: 36,
    ranksep: 96,
    edgesep: 24,
    marginx: 40,
    marginy: 40,
  });
  g.setDefaultEdgeLabel(() => ({}));

  const entityMap = new Map<number, EntityGraphNode>();
  for (const entity of sortedEntities) {
    entityMap.set(entity.id, entity);
    g.setNode(String(entity.id), { width: NODE_WIDTH, height: NODE_HEIGHT });
  }

  const validEdges: EntityGraphEdge[] = [];
  for (const edge of sortedEdges) {
    if (entityMap.has(edge.source_entity_id) && entityMap.has(edge.target_entity_id)) {
      validEdges.push(edge);
      g.setEdge(
        String(edge.source_entity_id),
        String(edge.target_entity_id),
        { width: 64, height: 20 },
        String(edge.id),
      );
    }
  }

  dagreLayout(g);

  const positionedNodes: PositionedEntityNode[] = [];
  let maxX = 0;
  let maxY = 0;

  for (const entity of sortedEntities) {
    const pos = g.node(String(entity.id)) as { x: number; y: number };
    const x = pos.x - NODE_WIDTH / 2;
    const y = pos.y - NODE_HEIGHT / 2;
    maxX = Math.max(maxX, x + NODE_WIDTH + 40);
    maxY = Math.max(maxY, y + NODE_HEIGHT + 40);
    positionedNodes.push({
      entity,
      x,
      y,
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
    });
  }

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

  const width = Math.max(maxX, NODE_WIDTH + 80);
  const height = Math.max(maxY, NODE_HEIGHT + 80);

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
