import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HandbookDiagramId } from '../data/handbook/types';
import { HandbookDiagramView } from './HandbookDiagrams';

const mermaidInitMock = vi.fn();
const mermaidRenderMock = vi.fn();

vi.mock('mermaid', () => ({
  default: {
    initialize: (...args: unknown[]) => mermaidInitMock(...args),
    render: (...args: unknown[]) => mermaidRenderMock(...args),
  },
}));

beforeEach(() => {
  mermaidInitMock.mockReset();
  mermaidRenderMock.mockReset();
  mermaidRenderMock.mockResolvedValue({
    svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40"><rect width="100" height="40" /></svg>',
  });
  document.documentElement.dataset.theme = 'dark';
  localStorage.clear();
  document.cookie = 'theme=; path=/; max-age=0';
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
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
  it('renders a sanitized themed Mermaid diagram for every HandbookDiagramId', async () => {
    for (const id of ALL_DIAGRAM_IDS) {
      mermaidRenderMock.mockResolvedValueOnce({
        svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40"><g><foreignObject width="100" height="40"><div><span onerror="alert(1)">Diagram Node</span><script>alert(1)</script></div></foreignObject></g></svg>',
      });
      const { unmount } = render(
        <HandbookDiagramView diagram={{ id, caption: `Diagram caption for \`${id}\`.` }} />,
      );

      const figure = screen.getByTestId(`diagram-${id}`);
      await waitFor(() => {
        const diagram = figure.querySelector('[role="img"]');
        expect(diagram).toBeTruthy();
        expect(diagram?.getAttribute('aria-label')).toBeTruthy();
        expect(diagram?.textContent).toContain('Diagram Node');
        expect(diagram?.innerHTML).not.toContain('onerror');
        expect(diagram?.innerHTML).not.toContain('<script');
      });
      const captionEl = figure.querySelector('[data-testid="diagram-caption"]');
      expect(captionEl?.textContent).toContain(id);
      expect(figure.getAttribute('role')).toBe('figure');
      expect(figure.getAttribute('aria-labelledby')).toBe(captionEl?.id);
      expect(figure.querySelector('code[data-slot="inline-code"]')?.textContent).toBe(id);

      unmount();
    }
  });

  it('switches Mermaid theme between dark and light and omits caption when omitted', async () => {
    document.documentElement.dataset.theme = 'light';
    render(<HandbookDiagramView diagram={{ id: 'factory-pipeline' }} />);

    const figure = screen.getByTestId('diagram-factory-pipeline');
    await waitFor(() => {
      expect(figure.querySelector('[role="img"]')).toBeTruthy();
    });
    expect(mermaidInitMock).toHaveBeenCalledWith(
      expect.objectContaining({ securityLevel: 'strict', theme: 'default' }),
    );
    expect(figure.querySelector('[data-testid="diagram-caption"]')).toBeNull();
    expect(figure.getAttribute('role')).toBe('figure');
    expect(figure.getAttribute('aria-label')).toBeTruthy();
  });

  it('shows error banner on Mermaid failure and handles non-Error rejections', async () => {
    mermaidRenderMock.mockRejectedValueOnce(new Error('Syntax error near line 2'));
    const { rerender } = render(<HandbookDiagramView diagram={{ id: 'two-repo-gitops' }} />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(screen.getByText('Syntax error near line 2')).toBeTruthy();

    mermaidRenderMock.mockRejectedValueOnce('bad');
    rerender(<HandbookDiagramView diagram={{ id: 'gateway-topology' }} />);
    await waitFor(() => {
      expect(screen.getByText('Invalid Mermaid syntax')).toBeTruthy();
    });
  });

  it('ignores stale render resolution and rejection after diagram changes', async () => {
    const staleResolve: { resolve?: (value: { svg: string }) => void } = {};
    mermaidRenderMock
      .mockImplementationOnce(
        () =>
          new Promise<{ svg: string }>((resolve) => {
            staleResolve.resolve = resolve;
          }),
      )
      .mockResolvedValueOnce({
        svg: '<svg xmlns="http://www.w3.org/2000/svg"><text>NEW_RESOLVE</text></svg>',
      });

    const { rerender } = render(<HandbookDiagramView diagram={{ id: 'two-repo-gitops' }} />);
    await waitFor(() => {
      expect(staleResolve.resolve).toBeDefined();
    });

    rerender(<HandbookDiagramView diagram={{ id: 'gateway-topology' }} />);
    await waitFor(() => {
      expect(screen.getByRole('img').textContent).toContain('NEW_RESOLVE');
    });

    await act(async () => {
      staleResolve.resolve?.({
        svg: '<svg xmlns="http://www.w3.org/2000/svg"><text>STALE_OLD</text></svg>',
      });
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(screen.getByRole('img').textContent).toContain('NEW_RESOLVE');

    const staleReject: { reject?: (reason: unknown) => void } = {};
    mermaidRenderMock
      .mockImplementationOnce(
        () =>
          new Promise<{ svg: string }>((_resolve, reject) => {
            staleReject.reject = reject;
          }),
      )
      .mockResolvedValueOnce({
        svg: '<svg xmlns="http://www.w3.org/2000/svg"><text>NEW_AFTER_REJECT</text></svg>',
      });

    rerender(<HandbookDiagramView diagram={{ id: 'restate-nats-flow' }} />);
    await waitFor(() => {
      expect(staleReject.reject).toBeDefined();
    });

    rerender(<HandbookDiagramView diagram={{ id: 'cognitive-memory' }} />);
    await waitFor(() => {
      expect(screen.getByRole('img').textContent).toContain('NEW_AFTER_REJECT');
    });

    await act(async () => {
      staleReject.reject?.(new Error('stale failure'));
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('img').textContent).toContain('NEW_AFTER_REJECT');
  });
});
