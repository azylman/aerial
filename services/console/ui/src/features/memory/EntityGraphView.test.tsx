import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Profiler, type ProfilerOnRenderCallback } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { EntityGraphAPIResponse } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { type FetchMock, json, stubFetch } from '../../test/fetch';
import EntityGraphView from './EntityGraphView';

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
    expect(screen.getByText('No entities in memory graph yet')).toBeTruthy();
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

  it('selects nodes, displays inspector details, and navigates to neighbor', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    render(<EntityGraphView />);

    expect(screen.getByText(/Select an entity node/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Alex (person)' }));
    expect(screen.getByText('Alex Z')).toBeTruthy();
    expect(screen.getByText('Works in San Francisco')).toBeTruthy();

    // Navigate to neighbor Ayda via inspector button
    fireEvent.click(screen.getByRole('button', { name: 'Ayda' }));
    expect(screen.getByText('Little A')).toBeTruthy();
    expect(screen.getByText('Attends Mandarin Toddler program')).toBeTruthy();
  });

  it('filters by kind pill and search input and supports zoom toolbar', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    render(<EntityGraphView />);

    fireEvent.click(screen.getByRole('button', { name: /^FAMILY / }));
    expect(screen.queryByRole('button', { name: 'Alex (person)' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Ayda (family)' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /^ALL / }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Search entity graph' }), {
      target: { value: 'San Francisco' },
    });
    expect(screen.getByRole('button', { name: 'Alex (person)' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Ayda (family)' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByText('120%')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
    expect(screen.getByText('100%')).toBeTruthy();
  });

  it('does not re-render when unrelated store slices update', () => {
    act(() => {
      useConsoleStore.getState().setEntityGraph(GRAPH_PAYLOAD);
    });
    const renders: string[] = [];
    const onRender: ProfilerOnRenderCallback = (id) => renders.push(id);
    render(
      <Profiler id="entity-graph" onRender={onRender}>
        <EntityGraphView />
      </Profiler>,
    );
    renders.length = 0;

    act(() => {
      useConsoleStore.getState().setSelectedAgent('other-agent');
      useConsoleStore.getState().failFacts('unrelated');
    });
    expect(renders).toEqual([]);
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

    fireEvent.wheel(canvas, { deltaY: -100 });
    expect(screen.getByText('110%')).toBeTruthy();
    fireEvent.wheel(canvas, { deltaY: 100 });
    expect(screen.getByText('100%')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Reset fit' }));
    expect(viewportGroup.getAttribute('transform')).toMatch(/^translate\(/);

    // Search with no matches and clear search button
    const searchInput = screen.getByRole('textbox', { name: 'Search entity graph' });
    fireEvent.change(searchInput, { target: { value: 'nonexistent-xyz' } });
    expect(screen.getByText('No entities match your filters')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Clear entity search' }));
    expect(screen.getByRole('button', { name: 'Alex (person)' })).toBeTruthy();
  });
});
