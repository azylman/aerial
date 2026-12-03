import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { HandbookDiagramId } from '../data/handbook/types';
import { HandbookDiagramView } from './HandbookDiagrams';

afterEach(() => {
  cleanup();
});

const ALL_DIAGRAM_IDS: readonly HandbookDiagramId[] = [
  'two-repo-gitops',
  'gateway-topology',
  'restate-nats-flow',
  'factory-pipeline',
  'cognitive-memory',
  'security-boundaries',
];

describe('HandbookDiagramView', () => {
  it('renders an accessible themed SVG for every HandbookDiagramId', () => {
    for (const id of ALL_DIAGRAM_IDS) {
      const { unmount } = render(
        <HandbookDiagramView diagram={{ id, caption: `Diagram caption for \`${id}\`.` }} />
      );

      const figure = screen.getByTestId(`diagram-${id}`);
      const svg = figure.querySelector('svg[role="img"]');
      expect(svg).toBeTruthy();
      const ariaLabel = svg?.getAttribute('aria-label');
      expect(ariaLabel).toBeTruthy();
      const titleEl = svg?.firstElementChild;
      expect(titleEl?.tagName.toLowerCase()).toBe('title');
      expect(titleEl?.textContent).toBe(ariaLabel);
      expect(figure.querySelector('figcaption')?.textContent).toContain(id);
      expect(figure.querySelector('code.handbook-inline-code')?.textContent).toBe(id);

      unmount();
    }
  });

  it('omits figcaption when caption is not provided', () => {
    render(<HandbookDiagramView diagram={{ id: 'factory-pipeline' }} />);
    const figure = screen.getByTestId('diagram-factory-pipeline');
    expect(figure.querySelector('figcaption')).toBeNull();
  });
});
