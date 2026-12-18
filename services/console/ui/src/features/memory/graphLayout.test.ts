import { describe, expect, it } from 'vitest';
import type { EntityGraphEdge, EntityGraphNode } from '../../api/types';
import {
  computeEntityGraphLayout,
  computeNeighborhood,
  entityKindCounts,
  filterEntityGraph,
  selectDefaultHubEntity,
} from './graphLayout';

const ENTITIES: readonly EntityGraphNode[] = [
  {
    id: 10,
    canonical_name: 'Alex',
    kind: 'person',
    summary: 'Principal engineer',
    source_agent: 'aerial',
    aliases: ['Alex Z'],
    facts: [
      {
        id: 1,
        entity_id: 10,
        fact_id: 101,
        fact_text: 'Lives in Oakland',
        source_thread_id: '',
        created_at: '2026-12-18T00:00:00Z',
        updated_at: '2026-12-18T00:00:00Z',
      },
    ],
    updated_at: '2026-12-18T00:00:00Z',
  },
  {
    id: 3,
    canonical_name: 'Ayda',
    kind: 'family',
    summary: 'Toddler daughter',
    source_agent: 'aerial',
    aliases: ['Little A'],
    facts: [
      {
        id: 2,
        entity_id: 3,
        fact_id: 102,
        fact_text: 'Attends Guidepost Montessori',
        source_thread_id: '',
        created_at: '2026-12-18T00:00:00Z',
        updated_at: '2026-12-18T00:00:00Z',
      },
    ],
    updated_at: '2026-12-18T00:00:00Z',
  },
  {
    id: 22,
    canonical_name: 'Guidepost Montessori',
    kind: 'org',
    summary: 'Mandarin Toddler school',
    source_agent: 'aerial',
    aliases: [],
    facts: [],
    updated_at: '2026-12-18T00:00:00Z',
  },
];

const EDGES: readonly EntityGraphEdge[] = [
  {
    id: 19,
    source_entity_id: 10,
    target_entity_id: 3,
    source_name: 'Alex',
    target_name: 'Ayda',
    relation: 'parent_of',
    notes: 'Daughter',
    updated_at: '2026-12-18T00:00:00Z',
  },
  {
    id: 25,
    source_entity_id: 3,
    target_entity_id: 22,
    source_name: 'Ayda',
    target_name: 'Guidepost Montessori',
    relation: 'attends',
    notes: 'Room 114',
    updated_at: '2026-12-18T00:00:00Z',
  },
];

function assertNonOverlappingAndBounded(
  layout: ReturnType<typeof computeEntityGraphLayout>,
  maxAspectRatio = 3,
): void {
  const aspect = Math.max(layout.width / layout.height, layout.height / layout.width);
  expect(aspect).toBeLessThan(maxAspectRatio);

  for (let i = 0; i < layout.nodes.length; i += 1) {
    const a = layout.nodes[i]!;
    for (let j = i + 1; j < layout.nodes.length; j += 1) {
      const b = layout.nodes[j]!;
      const overlapsX = a.x < b.x + b.width && a.x + a.width > b.x;
      const overlapsY = a.y < b.y + b.height && a.y + a.height > b.y;
      expect(overlapsX && overlapsY).toBe(false);
    }
  }
}

describe('graphLayout', () => {
  it('produces identical coordinates regardless of input order', () => {
    const layoutA = computeEntityGraphLayout(ENTITIES, EDGES);
    const layoutB = computeEntityGraphLayout([...ENTITIES].reverse(), [...EDGES].reverse());

    expect(layoutA).toEqual(layoutB);
    expect(layoutA.nodes).toHaveLength(3);
    expect(layoutA.edges).toHaveLength(2);
    expect(layoutA.width).toBeGreaterThan(0);
    expect(layoutA.height).toBeGreaterThan(0);
  });

  it('returns empty layout for empty entity list', () => {
    expect(computeEntityGraphLayout([], [])).toEqual({
      nodes: [],
      edges: [],
      width: 0,
      height: 0,
    });
  });

  it('counts entity kinds accurately', () => {
    const agentEntity: EntityGraphNode = {
      id: 44,
      canonical_name: 'HelperBot',
      kind: 'agent',
      summary: 'Autonomous assistant',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    };
    const counts = entityKindCounts([...ENTITIES, agentEntity]);
    expect(counts.ALL).toBe(4);
    expect(counts.person).toBe(1);
    expect(counts.family).toBe(1);
    expect(counts.org).toBe(1);
    expect(counts.agent).toBe(1);
    expect(counts.pet).toBe(0);
  });

  it('filters by kind including agent and prunes dangling edges', () => {
    const agentEntity: EntityGraphNode = {
      id: 44,
      canonical_name: 'HelperBot',
      kind: 'agent',
      summary: 'Autonomous assistant',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    };
    const agentEdge: EntityGraphEdge = {
      id: 45,
      source_entity_id: 44,
      target_entity_id: 10,
      source_name: 'HelperBot',
      target_name: 'Alex',
      relation: 'agent_of',
      notes: 'Operator link',
      updated_at: '2026-12-18T00:00:00Z',
    };

    const res = filterEntityGraph(ENTITIES, EDGES, 'family', '');
    expect(res.entities.map((e) => e.canonical_name)).toEqual(['Ayda']);
    expect(res.edges).toHaveLength(0);

    const agentRes = filterEntityGraph([...ENTITIES, agentEntity], [...EDGES, agentEdge], 'agent', '');
    expect(agentRes.entities.map((e) => e.canonical_name)).toEqual(['HelperBot']);
    expect(agentRes.edges).toHaveLength(0);
  });

  it('filters by search across canonical_name, aliases, and facts', () => {
    expect(filterEntityGraph(ENTITIES, EDGES, 'ALL', 'little a').entities.map((e) => e.id)).toEqual([3]);
    expect(filterEntityGraph(ENTITIES, EDGES, 'ALL', 'oakland').entities.map((e) => e.id)).toEqual([10]);
    expect(filterEntityGraph(ENTITIES, EDGES, 'ALL', 'montessori').entities.map((e) => e.id)).toEqual([3, 22]);
    expect(filterEntityGraph(ENTITIES, EDGES, 'ALL', 'montessori').edges).toHaveLength(1);
  });

  it('computes 1-hop neighborhood with outgoing and incoming edges', () => {
    const hood = computeNeighborhood(3, EDGES);
    expect([...hood.nodeIds].sort((a, b) => a - b)).toEqual([3, 10, 22]);
    expect([...hood.edgeIds].sort((a, b) => a - b)).toEqual([19, 25]);
    expect(hood.outgoing.map((e) => e.id)).toEqual([25]);
    expect(hood.incoming.map((e) => e.id)).toEqual([19]);

    const emptyHood = computeNeighborhood(null, EDGES);
    expect(emptyHood.nodeIds.size).toBe(0);
    expect(emptyHood.edgeIds.size).toBe(0);
  });

  it('handles unknown kinds, empty kinds, and search by kind or summary', () => {
    const extra: EntityGraphNode = {
      id: 99,
      canonical_name: 'Mystery',
      kind: '  ',
      summary: 'Secret location',
      source_agent: '',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    };
    const counts = entityKindCounts([...ENTITIES, extra]);
    expect(counts.ALL).toBe(4);
    expect(filterEntityGraph([...ENTITIES, extra], EDGES, 'ALL', 'secret location').entities.map((e) => e.id)).toEqual([99]);
    expect(filterEntityGraph([...ENTITIES, extra], EDGES, 'ALL', 'person').entities.map((e) => e.id)).toEqual([10]);
  });

  it('lays out large hub-and-spoke + isolated graphs with balanced aspect ratio and no node overlap', () => {
    const manyEntities: EntityGraphNode[] = Array.from({ length: 60 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Entity ${idx + 1}`,
      kind: idx % 2 === 0 ? 'person' : 'org',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const hubEdges: EntityGraphEdge[] = Array.from({ length: 49 }, (_, idx) => ({
      id: idx + 1,
      source_entity_id: 1,
      target_entity_id: idx + 2,
      source_name: 'Entity 1',
      target_name: `Entity ${idx + 2}`,
      relation: 'knows',
      notes: '',
      updated_at: '2026-12-18T00:00:00Z',
    }));

    const layout = computeEntityGraphLayout(manyEntities, hubEdges);
    assertNonOverlappingAndBounded(layout);
  });

  it('lays out isolated-only entity sets in a balanced grid without overlap', () => {
    const isolatedOnly: EntityGraphNode[] = Array.from({ length: 6 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Isolated ${idx + 1}`,
      kind: 'place',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const layout = computeEntityGraphLayout(isolatedOnly, []);
    assertNonOverlappingAndBounded(layout, 3.2);
    expect(new Set(layout.nodes.map((n) => n.x)).size).toBeGreaterThan(1);
    expect(new Set(layout.nodes.map((n) => n.y)).size).toBeGreaterThan(1);
  });

  it('lays out 26 all-connected nodes in concentric rings without overlap', () => {
    const nodes: EntityGraphNode[] = Array.from({ length: 26 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Node ${idx + 1}`,
      kind: 'person',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const edges: EntityGraphEdge[] = Array.from({ length: 25 }, (_, idx) => ({
      id: idx + 1,
      source_entity_id: 1,
      target_entity_id: idx + 2,
      source_name: 'Node 1',
      target_name: `Node ${idx + 2}`,
      relation: 'linked',
      notes: '',
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const layout = computeEntityGraphLayout(nodes, edges);
    assertNonOverlappingAndBounded(layout);
  });

  it('selects default hub entity by degree, then facts count, then id ascending', () => {
    expect(selectDefaultHubEntity([], [])).toBeNull();

    // Ayda (id 3) has degree 2 (incoming from 10, outgoing to 22); Alex (id 10) and Guidepost (id 22) have degree 1.
    expect(selectDefaultHubEntity(ENTITIES, EDGES)).toBe(3);

    // Dangling edges pointing outside entities are ignored.
    const danglingEdges: readonly EntityGraphEdge[] = [
      {
        id: 99,
        source_entity_id: 22,
        target_entity_id: 999,
        source_name: 'Guidepost Montessori',
        target_name: 'Missing',
        relation: 'affiliated_with',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
      {
        id: 100,
        source_entity_id: 22,
        target_entity_id: 998,
        source_name: 'Guidepost Montessori',
        target_name: 'Missing 2',
        relation: 'affiliated_with',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
    ];
    // With no valid in-set edges, tie-break by facts.length descending (10 and 3 both have 1 fact), then id ascending -> 3.
    expect(selectDefaultHubEntity(ENTITIES, danglingEdges)).toBe(3);

    // When degree ties and facts.length differs, more facts wins even with a higher id.
    const factRich: EntityGraphNode = {
      ...ENTITIES[2]!,
      id: 50,
      facts: [...ENTITIES[0]!.facts, ...ENTITIES[1]!.facts],
    };
    expect(selectDefaultHubEntity([...ENTITIES, factRich], [])).toBe(50);
  });

  it('collapses parallel and bidirectional edges into a single PositionedEntityEdge with combined label', () => {
    const parallelEdges: readonly EntityGraphEdge[] = [
      {
        id: 1,
        source_entity_id: 10,
        target_entity_id: 3,
        source_name: 'Alex',
        target_name: 'Ayda',
        relation: 'parent_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
      {
        id: 2,
        source_entity_id: 3,
        target_entity_id: 10,
        source_name: 'Ayda',
        target_name: 'Alex',
        relation: 'child_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
      {
        id: 3,
        source_entity_id: 10,
        target_entity_id: 3,
        source_name: 'Alex',
        target_name: 'Ayda',
        relation: 'family_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
      {
        id: 4,
        source_entity_id: 3,
        target_entity_id: 22,
        source_name: 'Ayda',
        target_name: 'Guidepost Montessori',
        relation: 'attends',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      },
    ];

    const layout = computeEntityGraphLayout(ENTITIES, parallelEdges);
    expect(layout.edges).toHaveLength(2);

    const collapsed = layout.edges.find((e) => e.id === '3-10');
    expect(collapsed).toBeDefined();
    expect(collapsed!.bidirectional).toBe(true);
    expect(collapsed!.edgeIds).toEqual([1, 2, 3]);
    expect(collapsed!.edges).toHaveLength(3);
    expect(collapsed!.label).toBe('parent_of (+2)');

    const single = layout.edges.find((e) => e.id === '3-22');
    expect(single).toBeDefined();
    expect(single!.bidirectional).toBe(false);
    expect(single!.edgeIds).toEqual([4]);
    expect(single!.label).toBe('attends');
  });

  it('clusters disconnected components so small pairs stay adjacent in 100+ node graphs', () => {
    // 1 large hub component (30 nodes) + 10 small 2-node pairs + 55 isolated singletons = 105 nodes.
    const entities: EntityGraphNode[] = [];
    const edges: EntityGraphEdge[] = [];
    let edgeId = 1;

    for (let i = 1; i <= 105; i += 1) {
      entities.push({
        id: i,
        canonical_name: `Entity ${i}`,
        kind: i % 3 === 0 ? 'org' : 'person',
        summary: '',
        source_agent: 'aerial',
        aliases: [],
        facts: [],
        updated_at: '2026-12-18T00:00:00Z',
      });
    }

    // Large hub component: node 1 connected to 2..30
    for (let i = 2; i <= 30; i += 1) {
      edges.push({
        id: edgeId++,
        source_entity_id: 1,
        target_entity_id: i,
        source_name: 'Entity 1',
        target_name: `Entity ${i}`,
        relation: 'knows',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }

    // 10 small 2-node clusters: (31,32), (33,34), ..., (49,50)
    for (let p = 0; p < 10; p += 1) {
      const a = 31 + p * 2;
      const b = a + 1;
      edges.push({
        id: edgeId++,
        source_entity_id: a,
        target_entity_id: b,
        source_name: `Entity ${a}`,
        target_name: `Entity ${b}`,
        relation: 'agent_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }

    const layout = computeEntityGraphLayout(entities, edges);
    assertNonOverlappingAndBounded(layout, 3);
    expect(layout.nodes).toHaveLength(105);

    const byId = new Map(layout.nodes.map((n) => [n.entity.id, n]));
    // Each small pair should be adjacent (within 350px center-to-center).
    for (let p = 0; p < 10; p += 1) {
      const a = byId.get(31 + p * 2)!;
      const b = byId.get(32 + p * 2)!;
      const dist = Math.hypot(a.x - b.x, a.y - b.y);
      expect(dist).toBeLessThan(350);
    }

    // Radial edges in the large hub component should be clipped outside node centers.
    const hubEdge = layout.edges.find((e) => e.id === '1-2')!;
    const node1 = byId.get(1)!;
    const c1x = node1.x + node1.width / 2;
    const c1y = node1.y + node1.height / 2;
    expect(hubEdge.path).not.toContain(`M ${c1x.toFixed(1)} ${c1y.toFixed(1)}`);
  });

  it('lays out multi-depth BFS radial trees with subtrees grouped and handles self-loops', () => {
    const entities: EntityGraphNode[] = Array.from({ length: 30 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Node ${idx + 1}`,
      kind: 'person',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const edges: EntityGraphEdge[] = [];
    let eid = 1;
    // Root (1) -> ring-1 nodes (2..11)
    for (let i = 2; i <= 11; i += 1) {
      edges.push({
        id: eid++,
        source_entity_id: 1,
        target_entity_id: i,
        source_name: 'Node 1',
        target_name: `Node ${i}`,
        relation: 'knows',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }
    // Depth-2 subtrees: node 2 has 10 children (12..21), node 3 has 9 children (22..30)
    for (let i = 12; i <= 21; i += 1) {
      edges.push({
        id: eid++,
        source_entity_id: 2,
        target_entity_id: i,
        source_name: 'Node 2',
        target_name: `Node ${i}`,
        relation: 'member_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }
    for (let i = 22; i <= 30; i += 1) {
      edges.push({
        id: eid++,
        source_entity_id: 3,
        target_entity_id: i,
        source_name: 'Node 3',
        target_name: `Node ${i}`,
        relation: 'member_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }
    // Self-loop on root
    edges.push({
      id: eid++,
      source_entity_id: 1,
      target_entity_id: 1,
      source_name: 'Node 1',
      target_name: 'Node 1',
      relation: 'self_ref',
      notes: '',
      updated_at: '2026-12-18T00:00:00Z',
    });

    const layout = computeEntityGraphLayout(entities, edges);
    assertNonOverlappingAndBounded(layout, 3);
    expect(layout.nodes).toHaveLength(30);
    expect(layout.edges.some((e) => e.id === '1-1')).toBe(true);
  });

  it('staggers high-degree hub neighbors across concentric sub-rings without a giant empty void', () => {
    const directNeighborCount = 50;
    const secondaryChildCount = 10;
    const totalNodes = 1 + directNeighborCount + secondaryChildCount;
    const entities: EntityGraphNode[] = Array.from({ length: totalNodes }, (_, idx) => ({
      id: idx + 1,
      canonical_name: idx === 0 ? 'Hub' : `Entity ${idx + 1}`,
      kind: 'person',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));

    const edges: EntityGraphEdge[] = [];
    let eid = 1;
    // Hub (1) -> 50 direct neighbors (2..51)
    for (let i = 2; i <= 1 + directNeighborCount; i += 1) {
      edges.push({
        id: eid++,
        source_entity_id: 1,
        target_entity_id: i,
        source_name: 'Hub',
        target_name: `Entity ${i}`,
        relation: 'knows',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }
    // Secondary children off neighbors 2 and 3 (52..61)
    for (let i = 0; i < secondaryChildCount; i += 1) {
      const parentId = i < 5 ? 2 : 3;
      const childId = 2 + directNeighborCount + i;
      edges.push({
        id: eid++,
        source_entity_id: parentId,
        target_entity_id: childId,
        source_name: `Entity ${parentId}`,
        target_name: `Entity ${childId}`,
        relation: 'member_of',
        notes: '',
        updated_at: '2026-12-18T00:00:00Z',
      });
    }

    const layout = computeEntityGraphLayout(entities, edges);
    assertNonOverlappingAndBounded(layout, 3);
    expect(layout.nodes).toHaveLength(totalNodes);

    const byId = new Map(layout.nodes.map((n) => [n.entity.id, n]));
    const hub = byId.get(1)!;
    const hubCx = hub.x + hub.width / 2;
    const hubCy = hub.y + hub.height / 2;

    const depth1Distances: number[] = [];
    for (let i = 2; i <= 1 + directNeighborCount; i += 1) {
      const node = byId.get(i)!;
      const dist = Math.hypot(node.x + node.width / 2 - hubCx, node.y + node.height / 2 - hubCy);
      depth1Distances.push(dist);
    }

    // Neighbors should be staggered across multiple distinct radii.
    const distinctRadii = new Set(depth1Distances.map((r) => Math.round(r / 10) * 10));
    expect(distinctRadii.size).toBeGreaterThanOrEqual(2);

    // Innermost depth-1 neighbors should sit close to the hub (< 600px).
    const minDist = Math.min(...depth1Distances);
    expect(minDist).toBeLessThan(600);

    // Determinism check: reversed input produces identical coordinates.
    const reversedLayout = computeEntityGraphLayout([...entities].reverse(), [...edges].reverse());
    expect(reversedLayout.nodes.map((n) => ({ id: n.entity.id, x: n.x, y: n.y }))).toEqual(
      layout.nodes.map((n) => ({ id: n.entity.id, x: n.x, y: n.y })),
    );
  });
});
