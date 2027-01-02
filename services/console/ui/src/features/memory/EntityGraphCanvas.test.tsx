import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { EntityGraphEdge, EntityGraphNode } from '../../api/types';
import { EntityGraphCanvas } from './EntityGraphCanvas';
import { computeNeighborhood, type EntityGraphLayout } from './graphLayout';

function makeEntity(id: number, name: string, kind = 'person'): EntityGraphNode {
  return {
    id,
    canonical_name: name,
    kind,
    summary: '',
    source_agent: 'aerial',
    aliases: [],
    facts: [],
    updated_at: '2026-12-18T00:00:00Z',
  };
}

function makeRawEdge(id: number, source: number, target: number, relation: string): EntityGraphEdge {
  return {
    id,
    source_entity_id: source,
    target_entity_id: target,
    source_name: `Entity ${source}`,
    target_name: `Entity ${target}`,
    relation,
    notes: '',
    updated_at: '2026-12-18T00:00:00Z',
  };
}

function makeLargeLayout(): { layout: EntityGraphLayout; rawEdges: readonly EntityGraphEdge[] } {
  const rawEdges = [
    makeRawEdge(1, 1, 2, 'visible_edge'),
    makeRawEdge(2, 1, 3, 'second_edge'),
  ];
  const layout: EntityGraphLayout = {
    width: 6000,
    height: 6000,
    nodes: [
      { entity: makeEntity(1, 'Hub'), x: 100, y: 100, width: 188, height: 64 },
      { entity: makeEntity(2, 'Peer A'), x: 340, y: 100, width: 188, height: 64 },
      { entity: makeEntity(3, 'Peer B'), x: 340, y: 220, width: 188, height: 64 },
    ],
    edges: [
      {
        id: '1-2',
        sourceEntityId: 1,
        targetEntityId: 2,
        edges: [rawEdges[0]!],
        edgeIds: [1],
        bidirectional: false,
        label: 'visible_edge',
        path: 'M 288.0 132.0 L 340.0 132.0',
        labelX: 314,
        labelY: 132,
      },
      {
        id: '1-3',
        sourceEntityId: 1,
        targetEntityId: 3,
        edges: [rawEdges[1]!],
        edgeIds: [2],
        bidirectional: false,
        label: 'second_edge',
        path: 'M 288.0 132.0 L 340.0 252.0',
        labelX: 314,
        labelY: 192,
      },
    ],
  };
  return { layout, rawEdges };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('EntityGraphCanvas', () => {
  it('frames synchronously via useLayoutEffect before mounting edge and node groups', () => {
    const { layout, rawEdges } = makeLargeLayout();
    const container = document.createElement('div');
    document.body.appendChild(container);
    const root = createRoot(container);

    const liveMounts: Array<{ transform: string }> = [];
    const origAppendChild = Node.prototype.appendChild;
    const appendSpy = vi.spyOn(Node.prototype, 'appendChild').mockImplementation(function <T extends Node>(
      this: Node,
      child: T,
    ): T {
      if (
        child instanceof Element &&
        child.tagName.toLowerCase() === 'g' &&
        child.querySelector('.entity-graph-edges, .entity-graph-nodes') !== null &&
        this instanceof Element &&
        this.classList.contains('entity-graph-svg')
      ) {
        liveMounts.push({
          transform: child.getAttribute('transform') ?? '',
        });
      }
      return origAppendChild.call(this, child) as T;
    });

    try {
      // flushSync runs useLayoutEffect synchronously without flushing passive useEffect.
      flushSync(() => {
        root.render(
          <EntityGraphCanvas
            layout={layout}
            selectedId={null}
            initialFocusId={1}
            neighborhood={computeNeighborhood(null, rawEdges)}
            focusRequest={null}
            onSelectEntity={vi.fn()}
          />,
        );
      });

      const viewportGroup = container.querySelector('.entity-graph-svg > g');
      expect(viewportGroup?.getAttribute('transform')).toContain('scale(0.650)');
      expect(container.querySelector('.entity-graph-zoom-readout')?.textContent).toBe('65%');
      expect(container.querySelector('.entity-graph-edges')).not.toBeNull();
      expect(container.querySelector('.entity-graph-nodes')).not.toBeNull();
      // The edges and nodes groups attach to the live SVG exactly once, already at the framed 0.650 transform.
      expect(liveMounts).toHaveLength(1);
      expect(liveMounts[0]?.transform).toContain('scale(0.650)');
    } finally {
      appendSpy.mockRestore();
      act(() => {
        root.unmount();
      });
      container.remove();
    }
  });

  it('hides non-highlighted edge labels below 85% zoom and shows them at or above 85% or when highlighted', () => {
    const { layout, rawEdges } = makeLargeLayout();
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

    // Initial large-graph framing lands at 65% (< 85%): edges mount, non-highlighted labels stay hidden.
    expect(screen.getByText('65%')).toBeTruthy();
    expect(document.querySelectorAll('.entity-edge')).toHaveLength(2);
    expect(document.querySelectorAll('.entity-edge-label')).toHaveLength(0);

    // Selecting Node 1 highlights its edges: labels stay visible at 65% zoom.
    rerender(
      <EntityGraphCanvas
        layout={layout}
        selectedId={1}
        initialFocusId={1}
        neighborhood={computeNeighborhood(1, rawEdges)}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );
    expect(document.querySelectorAll('.entity-edge-label')).toHaveLength(2);
    expect(screen.getByText('visible_edge')).toBeTruthy();

    // Clear selection: labels hide again at 65%.
    rerender(
      <EntityGraphCanvas
        layout={layout}
        selectedId={null}
        initialFocusId={1}
        neighborhood={computeNeighborhood(null, rawEdges)}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );
    expect(document.querySelectorAll('.entity-edge-label')).toHaveLength(0);

    // One Zoom in step from 65% -> 78% (still < 85%): labels remain hidden.
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByText('78%')).toBeTruthy();
    expect(document.querySelectorAll('.entity-edge-label')).toHaveLength(0);

    // Second Zoom in step from 78% -> 94% (>= 85%): non-highlighted labels appear.
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByText('94%')).toBeTruthy();
    expect(document.querySelectorAll('.entity-edge-label')).toHaveLength(2);
    expect(screen.getByText('visible_edge')).toBeTruthy();
    expect(screen.getByText('second_edge')).toBeTruthy();
  });

  it('re-frames cleanly when layout changes while preserving edge groups', () => {
    const { layout, rawEdges } = makeLargeLayout();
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
    expect(screen.getByText('65%')).toBeTruthy();

    const smallLayout: EntityGraphLayout = {
      width: 400,
      height: 300,
      nodes: [
        { entity: makeEntity(1, 'Hub'), x: 20, y: 20, width: 188, height: 64 },
        { entity: makeEntity(2, 'Peer A'), x: 210, y: 20, width: 188, height: 64 },
      ],
      edges: [layout.edges[0]!],
    };
    rerender(
      <EntityGraphCanvas
        layout={smallLayout}
        selectedId={null}
        initialFocusId={1}
        neighborhood={computeNeighborhood(null, [rawEdges[0]!])}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );

    expect(screen.getByText('100%')).toBeTruthy();
    expect(screen.getByText('visible_edge')).toBeTruthy();
  });

  it('exposes interactive nodes inside a role="group" SVG with touch-targeted zoom controls and reduced-motion guards', () => {
    const { layout, rawEdges } = makeLargeLayout();
    render(
      <EntityGraphCanvas
        layout={layout}
        selectedId={null}
        initialFocusId={1}
        neighborhood={computeNeighborhood(null, rawEdges)}
        focusRequest={null}
        onSelectEntity={vi.fn()}
      />,
    );

    const svg = screen.getByRole('group', {
      name: 'Entity relationship graph with 3 entities and 2 relationships',
    });
    expect(svg.tagName.toLowerCase()).toBe('svg');
    expect(screen.getByRole('button', { name: 'Hub (person)' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Zoom in' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Zoom out' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Reset fit' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Focus selected entity' }).getAttribute('data-touch-target')).toBe('true');
    expect(svg.querySelector('.entity-edge')?.getAttribute('class')).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(svg.querySelector('.entity-node')?.getAttribute('class')).toContain('[[data-motion=reduced]_&]:transition-none');
  });
});
