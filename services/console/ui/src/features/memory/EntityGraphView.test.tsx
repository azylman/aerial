import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { EntityGraphAPIResponse } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { type FetchMock, json, stubFetch } from '../../test/fetch';
import { EntityGraphCanvas } from './EntityGraphCanvas';
import EntityGraphView from './EntityGraphView';
import { computeEntityGraphLayout, computeNeighborhood } from './graphLayout';

const GRAPH_PAYLOAD: EntityGraphAPIResponse = {
  status: 'ok',
  entities: [
    {
      id: 1,
      canonical_name: 'Alex',
      kind: 'person',
      summary: 'Principal engineer',
      source_agent: 'aerial',
      aliases: ['Alex Z'],
      facts: [
        {
          id: 10,
          entity_id: 1,
          fact_id: 501,
          fact_text: 'Works in San Francisco',
          source_thread_id: '',
          created_at: '2026-12-18T00:00:00Z',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
      updated_at: '2026-12-18T00:00:00Z',
    },
    {
      id: 2,
      canonical_name: 'Ayda',
      kind: 'family',
      summary: 'Toddler daughter',
      source_agent: 'aerial',
      aliases: ['Little A'],
      facts: [
        {
          id: 11,
          entity_id: 2,
          fact_id: 502,
          fact_text: 'Attends Mandarin Toddler program',
          source_thread_id: '',
          created_at: '2026-12-18T00:00:00Z',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
      updated_at: '2026-12-18T00:00:00Z',
    },
  ],
  edges: [
    {
      id: 99,
      source_entity_id: 1,
      target_entity_id: 2,
      source_name: 'Alex',
      target_name: 'Ayda',
      relation: 'parent_of',
      notes: 'Daughter',
      updated_at: '2026-12-18T00:00:00Z',
    },
  ],
};

let fetchMock: FetchMock;

beforeEach(() => {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  fetchMock = stubFetch();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('EntityGraphView', () => {
  it('renders loading state and fetches entity graph on mount', () => {
    fetchMock.mockImplementation(() => new Promise(() => {}));
    render(<EntityGraphView />);
    expect(document.querySelector('.entity-graph-loading')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/entities/graph');
  });

  it('renders empty state when graph has no entities', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph({ entities: [], edges: [], status: 'ok' });
    });
    render(<EntityGraphView />);
    // Empty state uses a semantic heading and inspector exposes a complementary landmark.
    expect(screen.getByRole('heading', { level: 3, name: 'No entities in memory graph yet' })).toBeTruthy();
  });

  it('renders error alert and recovers on Retry', async () => {
    act(() => {
      useConsoleStore.getState().failEntityGraph('HTTP 503');
    });
    render(<EntityGraphView />);
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('HTTP 503');

    fetchMock.mockImplementation(() => json(200, GRAPH_PAYLOAD));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await vi.waitFor(() => expect(useConsoleStore.getState().memory.graph.data).not.toBeNull());
    });
    expect(screen.getByRole('button', { name: 'Alex (person)' })).toBeTruthy();
  });

  it('starts with no forced selection, selects on click, navigates to neighbor, and deselects on re-click or canvas click', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    render(<EntityGraphView />);

    // No forced selection on load: no dimmed nodes and Focus selected button is disabled.
    expect(document.querySelectorAll('.entity-node.dimmed')).toHaveLength(0);
    const focusBtn = screen.getByRole('button', { name: 'Focus selected entity' }) as HTMLButtonElement;
    expect(focusBtn.disabled).toBe(true);
    expect(screen.queryByText('Alex Z')).toBeNull();

    // Select Alex via node click
    const alexNode = screen.getByRole('button', { name: 'Alex (person)' });
    fireEvent.click(alexNode);
    const inspector = screen.getByRole('complementary', { name: 'Inspector for Alex' });
    expect(inspector).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Outgoing Relations (1)' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Incoming Relations (0)' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Linked Facts (1)' })).toBeTruthy();
    expect(screen.getByText('Alex Z')).toBeTruthy();
    expect(screen.getByText('Works in San Francisco')).toBeTruthy();
    expect(focusBtn.disabled).toBe(false);

    // Navigate to neighbor Ayda via inspector button
    fireEvent.click(screen.getByRole('button', { name: 'Ayda' }));
    expect(screen.getByText('Little A')).toBeTruthy();
    expect(screen.getByText('Attends Mandarin Toddler program')).toBeTruthy();

    // Re-clicking already-selected node deselects it
    fireEvent.click(screen.getByRole('button', { name: 'Ayda (family)' }));
    expect(screen.queryByText('Little A')).toBeNull();
    expect(focusBtn.disabled).toBe(true);

    // Re-select Alex, then click empty canvas without dragging to deselect
    fireEvent.click(alexNode);
    expect(screen.getByText('Alex Z')).toBeTruthy();
    const canvas = document.querySelector('.entity-graph-canvas-wrap') as HTMLElement;
    canvas.setPointerCapture = vi.fn();
    canvas.releasePointerCapture = vi.fn();
    canvas.hasPointerCapture = vi.fn(() => true);
    fireEvent.pointerDown(canvas, { button: 0, pointerId: 1, clientX: 50, clientY: 50 });
    fireEvent.pointerUp(canvas, { pointerId: 1, clientX: 50, clientY: 50 });
    expect(screen.queryByText('Alex Z')).toBeNull();
  });

  it('zooms around container center and focuses selected node', () => {
    const hubPayload: EntityGraphAPIResponse = {
      status: 'ok',
      entities: [
        ...GRAPH_PAYLOAD.entities,
        {
          id: 3,
          canonical_name: 'Guidepost',
          kind: 'org',
          summary: 'School',
          source_agent: 'aerial',
          aliases: ['GP'],
          facts: [],
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
      edges: [
        ...GRAPH_PAYLOAD.edges,
        {
          id: 101,
          source_entity_id: 2,
          target_entity_id: 3,
          source_name: 'Ayda',
          target_name: 'Guidepost',
          relation: 'attends',
          notes: '',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
    };

    act(() => {
      useConsoleStore.getState().setEntityGraph(hubPayload);
    });
    render(<EntityGraphView />);

    // Select Ayda (id 2) explicitly
    fireEvent.click(screen.getByRole('button', { name: 'Ayda (family)' }));
    expect(screen.getByText('Little A')).toBeTruthy();
    expect(screen.getByText('Attends Mandarin Toddler program')).toBeTruthy();

    const viewportGroup = document.querySelector('.entity-graph-svg > g') as SVGGElement;
    const parseTransform = () => {
      const raw = viewportGroup.getAttribute('transform') ?? '';
      const match = /^translate\(([-\d.]+),\s*([-\d.]+)\)\s*scale\(([-\d.]+)\)$/.exec(raw);
      expect(match).not.toBeNull();
      return {
        x: Number.parseFloat(match![1]!),
        y: Number.parseFloat(match![2]!),
        scale: Number.parseFloat(match![3]!),
      };
    };

    // Zoom in around default container center (400, 260) and verify world center stays anchored.
    const before = parseTransform();
    const worldCenterXBefore = (400 - before.x) / before.scale;
    const worldCenterYBefore = (260 - before.y) / before.scale;

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    const afterIn = parseTransform();
    expect(afterIn.scale).toBeGreaterThan(before.scale);
    expect((400 - afterIn.x) / afterIn.scale).toBeCloseTo(worldCenterXBefore, 0);
    expect((260 - afterIn.y) / afterIn.scale).toBeCloseTo(worldCenterYBefore, 0);

    // Zoom out below 65%, then click Focus selected entity to verify scale bumps to 75%.
    for (let i = 0; i < 6; i += 1) {
      fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
    }
    const zoomedOut = parseTransform();
    expect(zoomedOut.scale).toBeLessThan(0.65);

    const focusBtn = screen.getByRole('button', { name: 'Focus selected entity' }) as HTMLButtonElement;
    expect(focusBtn.disabled).toBe(false);
    fireEvent.click(focusBtn);
    const focused = parseTransform();
    expect(focused.scale).toBeGreaterThanOrEqual(0.75);
  });

  it('frames large graphs on the default hub, reacts to ResizeObserver before interaction, and hides unhighlighted edge labels when zoomed out', () => {
    let resizeCallback: ResizeObserverCallback | null = null;
    const disconnect = vi.fn();
    class MockResizeObserver {
      constructor(cb: ResizeObserverCallback) {
        resizeCallback = cb;
      }
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = disconnect;
    }
    vi.stubGlobal('ResizeObserver', MockResizeObserver);

    const largeEntities = Array.from({ length: 60 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Node ${idx + 1}`,
      kind: idx % 2 === 0 ? 'person' : 'org',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const largeEdges = Array.from({ length: 59 }, (_, idx) => ({
      id: idx + 1,
      source_entity_id: idx === 0 ? 1 : idx < 30 ? 1 : 2,
      target_entity_id: idx + 2,
      source_name: idx < 30 ? 'Node 1' : 'Node 2',
      target_name: `Node ${idx + 2}`,
      relation: 'linked_to',
      notes: '',
      updated_at: '2026-12-18T00:00:00Z',
    }));

    act(() => {
      useConsoleStore.getState().setEntityGraph({
        status: 'ok',
        entities: largeEntities,
        edges: largeEdges,
      });
    });
    render(<EntityGraphView />);

    // Large graph fit scale is < 0.45, so initial viewport centers on default hub at 65% scale.
    expect(screen.getByText('65%')).toBeTruthy();

    // Trigger ResizeObserver before user interaction: should stay at 65% without throwing.
    expect(resizeCallback).not.toBeNull();
    act(() => {
      resizeCallback?.([], {} as ResizeObserver);
    });
    expect(screen.getByText('65%')).toBeTruthy();

    // Select Node 1 so its incident edges stay highlighted, then Reset fit zooms out below 45%: only highlighted edges keep their labels.
    fireEvent.click(screen.getByRole('button', { name: 'Node 1 (person)' }));
    fireEvent.click(screen.getByRole('button', { name: 'Reset fit' }));
    const zoomReadout = document.querySelector('.entity-graph-zoom-readout') as HTMLElement;
    const fitZoom = Number.parseInt(zoomReadout.textContent?.replace('%', '') ?? '0', 10);
    expect(fitZoom).toBeLessThan(45);

    const renderedLabels = document.querySelectorAll('.entity-edge-label').length;
    expect(renderedLabels).toBeGreaterThan(0);
    expect(renderedLabels).toBeLessThan(largeEdges.length);

    // After user interaction (Reset fit), ResizeObserver does not override the user's viewport.
    act(() => {
      resizeCallback?.([], {} as ResizeObserver);
    });
    expect(Number.parseInt(zoomReadout.textContent?.replace('%', '') ?? '0', 10)).toBe(fitZoom);
  });

  it('disables Focus selected when selectedId is null, falls back to layout center, and clamps at MAX_ZOOM', () => {
    const largeEntities = Array.from({ length: 40 }, (_, idx) => ({
      id: idx + 1,
      canonical_name: `Node ${idx + 1}`,
      kind: 'person',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    }));
    const layout = computeEntityGraphLayout(largeEntities, []);
    render(
      <EntityGraphCanvas
        layout={layout}
        selectedId={null}
        initialFocusId={null}
        neighborhood={computeNeighborhood(null, [])}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );

    const focusBtn = screen.getByRole('button', { name: 'Focus selected entity' }) as HTMLButtonElement;
    expect(focusBtn.disabled).toBe(true);

    // Zoom in repeatedly until clamped at MAX_ZOOM (250%)
    const zoomInBtn = screen.getByRole('button', { name: 'Zoom in' });
    for (let i = 0; i < 12; i += 1) {
      fireEvent.click(zoomInBtn);
    }
    expect(screen.getByText('250%')).toBeTruthy();
  });

  it('filters by kind pill and search input and supports zoom toolbar', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    render(<EntityGraphView />);

    fireEvent.click(screen.getByRole('button', { name: /^FAMILY / }));
    // Re-clicking the active entity kind pill keeps it selected.
    fireEvent.click(screen.getByRole('button', { name: /^FAMILY / }));
    expect(screen.queryByRole('button', { name: 'Alex (person)' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Ayda (family)' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /^ALL / }));
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search entity graph' }), {
      target: { value: 'San Francisco' },
    });
    expect(screen.getByRole('button', { name: 'Alex (person)' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Ayda (family)' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByText('120%')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
    expect(screen.getByText('100%')).toBeTruthy();
  });

  it('renders AGENT filter pill, filters agent entities, and applies kind-agent node class', () => {
    const agentPayload: EntityGraphAPIResponse = {
      status: 'ok',
      entities: [
        ...GRAPH_PAYLOAD.entities,
        {
          id: 3,
          canonical_name: 'HelperBot',
          kind: 'agent',
          summary: 'Autonomous assistant',
          source_agent: 'aerial',
          aliases: ['HB'],
          facts: [],
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
      edges: [
        ...GRAPH_PAYLOAD.edges,
        {
          id: 102,
          source_entity_id: 3,
          target_entity_id: 1,
          source_name: 'HelperBot',
          target_name: 'Alex',
          relation: 'agent_of',
          notes: 'Operator',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
    };

    act(() => {
      useConsoleStore.getState().setEntityGraph(agentPayload);
    });
    render(<EntityGraphView />);

    const agentPill = screen.getByRole('button', { name: /^AGENT / });
    expect(agentPill.textContent).toContain('1');

    const agentNode = screen.getByRole('button', { name: 'HelperBot (agent)' });
    expect(agentNode.classList.contains('kind-agent')).toBe(true);

    fireEvent.click(agentPill);
    expect(screen.getByRole('button', { name: 'HelperBot (agent)' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Alex (person)' })).toBeNull();
  });

  it('supports pointer drag-pan, wheel zoom, reset fit, keyboard selection, and search clear', () => {
    const richPayload: EntityGraphAPIResponse = {
      status: 'ok',
      entities: [
        ...GRAPH_PAYLOAD.entities,
        {
          id: 3,
          canonical_name: 'Very Long Entity Canonical Name Exceeding Limit',
          kind: 'custom_unknown',
          summary: '',
          source_agent: '',
          aliases: [],
          facts: [],
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
      edges: [
        ...GRAPH_PAYLOAD.edges,
        {
          id: 100,
          source_entity_id: 2,
          target_entity_id: 3,
          source_name: '',
          target_name: '',
          relation: 'very_long_relationship_label_name',
          notes: '',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
    };

    act(() => {
      useConsoleStore.getState().setEntityGraph(richPayload);
      useConsoleStore.getState().failEntityGraph('stale warning');
    });
    render(<EntityGraphView />);

    // Inline error alert when cached data exists
    expect(screen.getByRole('alert').textContent).toContain('stale warning');

    // Keyboard select node via Enter and Space
    const node1 = screen.getByRole('button', { name: 'Alex (person)' });
    fireEvent.keyDown(node1, { key: 'Enter' });
    expect(screen.getByText('Alex Z')).toBeTruthy();

    const node3 = screen.getByRole('button', { name: /Very Long Entity/ });
    fireEvent.keyDown(node3, { key: ' ' });
    expect(screen.getByText('No outgoing relations.')).toBeTruthy();
    expect(screen.getByText('No linked facts.')).toBeTruthy();

    // Navigate via incoming relation button (fallback label Entity #2)
    fireEvent.click(screen.getByRole('button', { name: 'Entity #2' }));
    expect(screen.getByText('Little A')).toBeTruthy();

    // Pointer drag-pan & wheel zoom & reset fit on canvas wrapper
    const canvas = document.querySelector('.entity-graph-canvas-wrap') as HTMLElement;
    const viewportGroup = document.querySelector('.entity-graph-svg > g') as SVGGElement;
    canvas.setPointerCapture = vi.fn();
    canvas.releasePointerCapture = vi.fn();
    canvas.hasPointerCapture = vi.fn(() => true);

    const beforeTransform = viewportGroup.getAttribute('transform');
    fireEvent.pointerDown(canvas, { button: 2, pointerId: 1, clientX: 10, clientY: 10 });
    fireEvent.pointerDown(node1, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(canvas, { pointerId: 1, clientX: 20, clientY: 20 });
    fireEvent.pointerUp(canvas, { pointerId: 1, clientX: 20, clientY: 20 });
    fireEvent.keyDown(node1, { key: 'Tab' });
    expect(viewportGroup.getAttribute('transform')).toBe(beforeTransform);

    fireEvent.pointerDown(canvas, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(canvas, { pointerId: 1, clientX: 40, clientY: 35 });
    fireEvent.pointerUp(canvas, { pointerId: 1, clientX: 40, clientY: 35 });
    expect(viewportGroup.getAttribute('transform')).not.toBe(beforeTransform);

    const zoomReadout = document.querySelector('.entity-graph-zoom-readout') as HTMLElement;
    const parseZoom = () => Number.parseInt(zoomReadout.textContent?.replace('%', '') ?? '0', 10);
    const initialZoom = parseZoom();
    expect(initialZoom).toBeGreaterThan(0);

    fireEvent.wheel(canvas, { deltaY: -100 });
    expect(parseZoom()).toBeGreaterThan(initialZoom);
    fireEvent.wheel(canvas, { deltaY: 100 });
    expect(parseZoom()).toBe(initialZoom);

    fireEvent.click(screen.getByRole('button', { name: 'Reset fit' }));
    expect(viewportGroup.getAttribute('transform')).toMatch(/^translate\(/);

    // Search with no matches and clear search button
    const searchInput = screen.getByRole('searchbox', { name: 'Search entity graph' });
    fireEvent.change(searchInput, { target: { value: 'nonexistent-xyz' } });
    expect(screen.getByText('No entities match your filters')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Clear entity search' }));
    expect(screen.getByRole('button', { name: 'Alex (person)' })).toBeTruthy();
  });

  it('preserves full inspector relations under active kind/search filters and resets filters when navigating to a hidden neighbor', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    render(<EntityGraphView />);

    // Filter to PERSON only (hides Ayda which is kind=family)
    fireEvent.click(screen.getByRole('button', { name: /^PERSON / }));
    expect(screen.queryByRole('button', { name: 'Ayda (family)' })).toBeNull();

    // Select Alex: inspector should still show outgoing relation to Ayda from allEdges
    fireEvent.click(screen.getByRole('button', { name: 'Alex (person)' }));
    const aydaNavBtn = screen.getByRole('button', { name: 'Ayda' });
    expect(aydaNavBtn).toBeTruthy();

    // Clicking Ayda in inspector resets kindFilter to ALL and selects Ayda
    fireEvent.click(aydaNavBtn);
    expect(screen.getByRole('button', { name: 'Ayda (family)' })).toBeTruthy();
    expect(screen.getByText('Little A')).toBeTruthy();
  });

  it('renders bidirectional collapsed edges with markerStart and markerEnd', () => {
    const bidirPayload: EntityGraphAPIResponse = {
      status: 'ok',
      entities: GRAPH_PAYLOAD.entities,
      edges: [
        ...GRAPH_PAYLOAD.edges,
        {
          id: 100,
          source_entity_id: 2,
          target_entity_id: 1,
          source_name: 'Ayda',
          target_name: 'Alex',
          relation: 'child_of',
          notes: '',
          updated_at: '2026-12-18T00:00:00Z',
        },
      ],
    };
    act(() => {
      useConsoleStore.getState().setEntityGraph(bidirPayload);
    });
    render(<EntityGraphView />);

    const edgeGroups = document.querySelectorAll('.entity-edge');
    expect(edgeGroups).toHaveLength(1);
    const pathEl = edgeGroups[0]!.querySelector('.entity-edge-path')!;
    expect(pathEl.getAttribute('marker-start')).toBe('url(#entity-arrow)');
    expect(pathEl.getAttribute('marker-end')).toBe('url(#entity-arrow)');
    expect(screen.getByText('parent_of (+1)')).toBeTruthy();
  });

  it('culls off-screen nodes and edges while preserving aria totals, selected/neighbor nodes, and ResizeObserver sizing', () => {
    let resizeCallback: ResizeObserverCallback | null = null;
    class MockResizeObserver {
      constructor(cb: ResizeObserverCallback) {
        resizeCallback = cb;
      }
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();
    }
    vi.stubGlobal('ResizeObserver', MockResizeObserver);

    const makeEntity = (id: number, name: string) => ({
      id,
      canonical_name: name,
      kind: 'person',
      summary: '',
      source_agent: 'aerial',
      aliases: [],
      facts: [],
      updated_at: '2026-12-18T00:00:00Z',
    });
    const makeRawEdge = (id: number, source: number, target: number, relation: string) => ({
      id,
      source_entity_id: source,
      target_entity_id: target,
      source_name: `Entity ${source}`,
      target_name: `Entity ${target}`,
      relation,
      notes: '',
      updated_at: '2026-12-18T00:00:00Z',
    });

    const rawEdges = [
      makeRawEdge(1, 1, 2, 'visible_to_far'),
      makeRawEdge(2, 2, 3, 'far_pair'),
      makeRawEdge(3, 4, 5, 'selected_far_pair'),
    ];
    const layout = {
      width: 6000,
      height: 6000,
      nodes: [
        { entity: makeEntity(1, 'In View'), x: 100, y: 100, width: 188, height: 64 },
        { entity: makeEntity(2, 'Far Two'), x: 4000, y: 4000, width: 188, height: 64 },
        { entity: makeEntity(3, 'Far Three'), x: 4400, y: 4000, width: 188, height: 64 },
        { entity: makeEntity(4, 'Far Selected'), x: 5000, y: 5000, width: 188, height: 64 },
        { entity: makeEntity(5, 'Far Neighbor'), x: 5400, y: 5000, width: 188, height: 64 },
      ],
      edges: [
        {
          id: '1-2',
          sourceEntityId: 1,
          targetEntityId: 2,
          edges: [rawEdges[0]!],
          edgeIds: [1],
          bidirectional: false,
          label: 'visible_to_far',
          path: 'M 288.0 132.0 L 4000.0 4032.0',
          labelX: 2144,
          labelY: 2082,
        },
        {
          id: '2-3',
          sourceEntityId: 2,
          targetEntityId: 3,
          edges: [rawEdges[1]!],
          edgeIds: [2],
          bidirectional: false,
          label: 'far_pair',
          path: 'M 4188.0 4032.0 L 4400.0 4032.0',
          labelX: 4294,
          labelY: 4032,
        },
        {
          id: '4-5',
          sourceEntityId: 4,
          targetEntityId: 5,
          edges: [rawEdges[2]!],
          edgeIds: [3],
          bidirectional: false,
          label: 'selected_far_pair',
          path: 'M 5188.0 5032.0 L 5400.0 5032.0',
          labelX: 5294,
          labelY: 5032,
        },
      ],
    };

    const { rerender } = render(
      <EntityGraphCanvas
        layout={layout}
        selectedId={null}
        initialFocusId={1}
        neighborhood={computeNeighborhood(null, rawEdges)}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );

    // SVG uses role="group" with full graph totals so focusable node descendants remain exposed.
    const svg = screen.getByRole('group', {
      name: 'Entity relationship graph with 5 entities and 3 relationships',
    });
    expect(svg).toBeTruthy();

    // Only the in-view node renders; all far off-screen nodes are culled.
    expect(screen.getByRole('button', { name: 'In View (person)' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Far Two (person)' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Far Three (person)' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Far Selected (person)' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Far Neighbor (person)' })).toBeNull();

    // Edge with an in-view endpoint stays rendered (its non-highlighted label is hidden at 65% < 85%);
    // edges between culled nodes are culled completely.
    const edgePaths = () =>
      Array.from(document.querySelectorAll('.entity-edge-path')).map((el) => el.getAttribute('d'));
    expect(edgePaths()).toEqual(['M 288.0 132.0 L 4000.0 4032.0']);
    expect(screen.queryByText('visible_to_far')).toBeNull();
    expect(screen.queryByText('far_pair')).toBeNull();
    expect(screen.queryByText('selected_far_pair')).toBeNull();

    // Selected and neighbor nodes (and their incident edge) stay rendered even when off-screen.
    rerender(
      <EntityGraphCanvas
        layout={layout}
        selectedId={4}
        initialFocusId={1}
        neighborhood={computeNeighborhood(4, rawEdges)}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );
    expect(screen.getByRole('button', { name: 'In View (person)' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Far Selected (person)' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Far Neighbor (person)' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Far Two (person)' })).toBeNull();
    expect(edgePaths()).toEqual(['M 288.0 132.0 L 4000.0 4032.0', 'M 5188.0 5032.0 L 5400.0 5032.0']);
    expect(screen.queryByText('visible_to_far')).toBeNull();
    expect(screen.getByText('selected_far_pair')).toBeTruthy();
    expect(screen.queryByText('far_pair')).toBeNull();

    // Expanding the container via ResizeObserver updates the culling viewport.
    const canvas = document.querySelector('.entity-graph-canvas-wrap') as HTMLElement;
    vi.spyOn(canvas, 'getBoundingClientRect').mockReturnValue({
      width: 6000,
      height: 6000,
      top: 0,
      left: 0,
      right: 6000,
      bottom: 6000,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    expect(resizeCallback).not.toBeNull();
    act(() => {
      resizeCallback?.([], {} as ResizeObserver);
    });
    expect(screen.getByRole('button', { name: 'Far Two (person)' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Far Three (person)' })).toBeTruthy();
  });
});
