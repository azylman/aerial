import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parseMarkdownDocument } from '../markdown';
import type { SidebarNode } from '../sidebar';
import { applyTheme, nextTheme, paintTheme, readDomTheme, readStoredTheme, subscribeTheme } from '../theme';
import { DocView } from './DocView';
import { MermaidBlock } from './MermaidBlock';
import { SearchDialog } from './SearchDialog';
import { Sidebar } from './Sidebar';
import { ThemeToggle } from './ThemeToggle';

const mermaidInitMock = vi.fn();
const mermaidRenderMock = vi.fn();

vi.mock('mermaid', () => ({
  default: {
    initialize: (...args: unknown[]) => mermaidInitMock(...args),
    render: (...args: unknown[]) => mermaidRenderMock(...args),
  },
}));

let ioCallback: IntersectionObserverCallback | null = null;
const observeMock = vi.fn();
const disconnectMock = vi.fn();

class MockIntersectionObserver {
  constructor(cb: IntersectionObserverCallback) {
    ioCallback = cb;
  }
  observe = observeMock;
  disconnect = disconnectMock;
  unobserve = vi.fn();
  takeRecords = () => [];
  root = null;
  rootMargin = '';
  thresholds = [0];
}

beforeEach(() => {
  ioCallback = null;
  observeMock.mockReset();
  disconnectMock.mockReset();
  vi.stubGlobal('IntersectionObserver', MockIntersectionObserver);
  mermaidInitMock.mockReset();
  mermaidRenderMock.mockReset();
  mermaidRenderMock.mockResolvedValue({
    svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" /></svg>',
  });
  document.documentElement.dataset.theme = 'dark';
  localStorage.clear();
  document.cookie = 'theme=; path=/; max-age=0';
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('theme helpers & ThemeToggle', () => {
  it('reads, paints, updates meta tag, subscribes, and toggles themes', async () => {
    const meta = document.createElement('meta');
    meta.name = 'theme-color';
    meta.content = '#211c30';
    document.head.appendChild(meta);

    const listener = vi.fn();
    const unsub = subscribeTheme(listener);

    paintTheme('light');
    expect(meta.content).toBe('#ebe5da');
    expect(readDomTheme()).toBe('light');
    expect(nextTheme('light')).toBe('dark');
    expect(nextTheme('dark')).toBe('light');

    applyTheme('dark');
    expect(readStoredTheme()).toBe('dark');
    expect(listener).toHaveBeenCalledWith('dark');

    // Storage failures must not prevent applyTheme or ThemeToggle from switching themes.
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('quota exceeded', 'QuotaExceededError');
    });
    const onThemeChange = vi.fn();
    const { rerender } = render(<ThemeToggle theme="dark" onThemeChange={onThemeChange} />);
    fireEvent.click(screen.getByRole('button', { name: 'Switch to light theme' }));
    expect(onThemeChange).toHaveBeenCalledWith('light');
    expect(document.documentElement.dataset.theme).toBe('light');
    setItemSpy.mockRestore();

    rerender(<ThemeToggle theme="light" onThemeChange={onThemeChange} />);
    fireEvent.click(screen.getByRole('button', { name: 'Switch to dark theme' }));
    expect(onThemeChange).toHaveBeenCalledWith('dark');
    expect(readDomTheme()).toBe('dark');
    expect(localStorage.getItem('aerial-theme')).toBe('dark');
    expect(document.cookie).toContain('theme=dark');

    unsub();
    listener.mockClear();
    act(() => {
      document.documentElement.dataset.theme = 'light';
    });
    await Promise.resolve();
    expect(listener).not.toHaveBeenCalled();

    meta.remove();
    // Covers paintTheme when no meta[name="theme-color"] tag exists.
    paintTheme('light');
    expect(readDomTheme()).toBe('light');
  });
});

describe('MermaidBlock', () => {
  it('renders SVG lazily, preserves foreignObject HTML labels, strips handlers, re-renders on theme change, and opens expand dialog', async () => {
    mermaidRenderMock.mockResolvedValueOnce({
      svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40"><g><foreignObject width="100" height="40"><div><span onerror="alert(1)">Node Label</span><script>alert(1)</script></div></foreignObject></g></svg>',
    });
    const { rerender } = render(<MermaidBlock code="flowchart LR\nA-->B" theme="dark" />);

    await waitFor(() => {
      const diagram = screen.getByRole('img', { name: 'Mermaid diagram' });
      expect(diagram.textContent).toContain('Node Label');
      expect(diagram.innerHTML).not.toContain('onerror');
      expect(diagram.innerHTML).not.toContain('<script');
    });
    expect(mermaidInitMock).toHaveBeenCalledWith(
      expect.objectContaining({ securityLevel: 'strict', theme: 'dark' }),
    );

    rerender(<MermaidBlock code="flowchart LR\nA-->B" theme="light" />);
    await waitFor(() => {
      expect(mermaidInitMock).toHaveBeenCalledWith(
        expect.objectContaining({ securityLevel: 'strict', theme: 'default' }),
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Expand diagram' }));
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Close expanded diagram' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
  });

  it('shows error banner with collapsible raw source on syntax error and handles non-Error', async () => {
    mermaidRenderMock.mockRejectedValueOnce(new Error('Syntax error near line 2'));
    const { rerender } = render(<MermaidBlock code="broken mermaid" theme="dark" />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(screen.getByText('Syntax error near line 2')).toBeTruthy();
    expect(screen.getByText('broken mermaid')).toBeTruthy();

    mermaidRenderMock.mockRejectedValueOnce('bad');
    rerender(<MermaidBlock code="bad" theme="dark" />);
    await waitFor(() => {
      expect(screen.getByText('Invalid Mermaid syntax')).toBeTruthy();
    });
  });

  it('ignores stale render resolution and rejection after code changes while mounted', async () => {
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

    const { rerender } = render(<MermaidBlock code="old-1" theme="dark" />);
    await waitFor(() => {
      expect(staleResolve.resolve).toBeDefined();
    });

    rerender(<MermaidBlock code="new-1" theme="dark" />);
    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Mermaid diagram' }).textContent).toContain('NEW_RESOLVE');
    });

    await act(async () => {
      staleResolve.resolve?.({
        svg: '<svg xmlns="http://www.w3.org/2000/svg"><text>STALE_OLD</text></svg>',
      });
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(screen.getByRole('img', { name: 'Mermaid diagram' }).textContent).toContain('NEW_RESOLVE');
    expect(screen.getByRole('img', { name: 'Mermaid diagram' }).textContent).not.toContain('STALE_OLD');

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

    rerender(<MermaidBlock code="old-2" theme="dark" />);
    await waitFor(() => {
      expect(staleReject.reject).toBeDefined();
    });

    rerender(<MermaidBlock code="new-2" theme="dark" />);
    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Mermaid diagram' }).textContent).toContain(
        'NEW_AFTER_REJECT',
      );
    });

    await act(async () => {
      staleReject.reject?.(new Error('stale failure'));
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('img', { name: 'Mermaid diagram' }).textContent).toContain(
      'NEW_AFTER_REJECT',
    );
  });
});

describe('Sidebar', () => {
  const nodes: SidebarNode[] = [
    {
      kind: 'section',
      title: 'Core',
      children: [
        {
          kind: 'link',
          title: 'Overview',
          href: '#/',
          filePath: 'README.md',
          external: false,
          children: [
            {
              kind: 'link',
              title: 'Sub',
              href: '#/sub',
              filePath: 'sub.md',
              external: false,
              children: [],
            },
          ],
        },
        {
          kind: 'link',
          title: 'Architecture',
          href: '#/architecture',
          filePath: 'architecture.md',
          external: false,
          children: [],
        },
        {
          kind: 'link',
          title: 'Status',
          href: 'https://status.example.com',
          filePath: null,
          external: true,
          children: [],
        },
      ],
    },
    {
      kind: 'section',
      title: 'Empty Section',
      children: [
        {
          kind: 'section',
          title: 'Nested Section',
          children: [],
        },
      ],
    },
  ];

  it('highlights active doc, handles nested links, external links, and mobile drawer', () => {
    const onNavigate = vi.fn();
    const onOpenSearch = vi.fn();
    const onMobileOpenChange = vi.fn();

    const { rerender } = render(
      <Sidebar
        nodes={nodes}
        activeFilePath="architecture.md"
        mobileOpen={false}
        onMobileOpenChange={onMobileOpenChange}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
      />,
    );
    rerender(
      <Sidebar
        nodes={nodes}
        activeFilePath="architecture.md"
        mobileOpen={true}
        onMobileOpenChange={onMobileOpenChange}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
      />,
    );

    rerender(
      <Sidebar
        nodes={nodes}
        activeFilePath="README.md"
        mobileOpen={true}
        onMobileOpenChange={onMobileOpenChange}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
      />,
    );
    const activeLinks = screen.getAllByRole('link', { name: 'Overview' });
    expect(activeLinks.some((el) => el.getAttribute('aria-current') === 'page')).toBe(true);

    fireEvent.click(activeLinks[activeLinks.length - 1]!);
    expect(onNavigate).toHaveBeenCalledWith('#/');
    expect(onMobileOpenChange).toHaveBeenCalledWith(false);

    const searchBtns = screen.getAllByRole('button', { name: 'Search docs' });
    fireEvent.click(searchBtns[searchBtns.length - 1]!);
    expect(onOpenSearch).toHaveBeenCalled();

    onNavigate.mockClear();
    const extLink = screen.getAllByRole('link', { name: 'Status' })[0]!;
    fireEvent.click(extLink);
    expect(extLink.getAttribute('target')).toBe('_blank');
    expect(onNavigate).not.toHaveBeenCalled();

    const brandLink = screen.getAllByRole('link', { name: 'Aerial Docs' })[0]!;
    fireEvent.click(brandLink);
    expect(onNavigate).toHaveBeenCalledWith('#/');
  });

  it('shows empty notice when sidebar index is empty and Mac shortcut hint', () => {
    Object.defineProperty(window.navigator, 'platform', {
      configurable: true,
      value: 'MacIntel',
    });
    render(
      <Sidebar
        nodes={[]}
        activeFilePath="README.md"
        mobileOpen={false}
        onMobileOpenChange={vi.fn()}
        onOpenSearch={vi.fn()}
        onNavigate={vi.fn()}
      />,
    );
    expect(screen.getByText('No sidebar index found.')).toBeTruthy();
    expect(screen.getByText('⌘K')).toBeTruthy();
  });
});

describe('SearchDialog', () => {
  it('lazily indexes sidebar docs, ranks matches, supports mouse/keyboard nav, and reuses cache', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url === './README.md') {
        return new Response('# Overview\nWelcome to Aerial docs portal.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './architecture.md') {
        return new Response('# Architecture\nMulti-node k3s cluster topology and networking.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './admin.md') {
        return new Response('# Admin\nShared architecture maintenance guide.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './zeta.md') {
        return new Response('# Zeta\nEqual score entry listed first.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './alpha.md') {
        return new Response('# Alpha\nEqual score entry listed second.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './plain.md') {
        return new Response('', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      return new Response('missing', { status: 404 });
    });

    const onSelect = vi.fn();
    const onOpenChange = vi.fn();
    // Place the body-only match ("Admin") first both alphabetically and in docs so
    // ranking is what promotes the title match ("Architecture") to index 0.
    // Place "Zeta" before "Alpha" in the shared "Tiebreak" section so alphabetical
    // tiebreaking is what promotes "Alpha" above "Zeta".
    const docs = [
      { title: 'Admin', filePath: 'admin.md', section: 'Core' },
      { title: 'Architecture', filePath: 'architecture.md', section: 'Core' },
      { title: 'Zeta', filePath: 'zeta.md', section: 'Tiebreak' },
      { title: 'Alpha', filePath: 'alpha.md', section: 'Tiebreak' },
      { title: '', filePath: 'plain.md', section: null },
      { title: 'Missing Doc', filePath: 'missing.md', section: 'Core' },
    ];

    const { rerender } = render(
      <SearchDialog open={false} onOpenChange={onOpenChange} docs={docs} onSelect={onSelect} />,
    );
    expect(fetchMock).not.toHaveBeenCalled();

    rerender(
      <SearchDialog open={true} onOpenChange={onOpenChange} docs={docs} onSelect={onSelect} />,
    );

    await waitFor(() => {
      expect(screen.getByRole('option', { name: /Architecture/ })).toBeTruthy();
    });

    const input = screen.getByRole('searchbox', { name: 'Search docs' });
    // Title match ("Architecture") must outrank body-only match ("Admin").
    fireEvent.change(input, { target: { value: 'architecture' } });
    await waitFor(() => {
      const options = screen.getAllByRole('option');
      expect(options).toHaveLength(2);
      expect(options[0]?.textContent).toContain('Architecture');
      expect(options[1]?.textContent).toContain('Admin');
    });

    const options = screen.getAllByRole('option');
    expect(options[0]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    expect(options[1]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    expect(options[0]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.mouseEnter(screen.getByRole('button', { name: /Admin/ }));
    expect(options[1]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(input, { key: 'Enter' });

    expect(onSelect).toHaveBeenCalledWith('#/admin');
    expect(onOpenChange).toHaveBeenCalledWith(false);

    // Equal-score section matches break ties alphabetically even when docs order is reversed.
    fireEvent.change(input, { target: { value: 'tiebreak' } });
    await waitFor(() => {
      const options = screen.getAllByRole('option');
      expect(options).toHaveLength(2);
      expect(options[0]?.textContent).toContain('Alpha');
      expect(options[1]?.textContent).toContain('Zeta');
    });

    // Click selection path.
    fireEvent.change(input, { target: { value: '' } });
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Overview/ })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: /Overview/ }));
    expect(onSelect).toHaveBeenCalledWith('#/');

    // Empty query matches path & Enter on empty list is a no-op.
    fireEvent.change(input, { target: { value: 'zzzz-no-hit' } });
    await waitFor(() => {
      expect(screen.getByText('No matching documents')).toBeTruthy();
    });
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent.keyDown(input, { key: 'Enter' });

    // Re-opening reuses cached entries and refetches only uncached 404 docs.
    const callsAfterFirstIndex = fetchMock.mock.calls.length;
    rerender(
      <SearchDialog open={false} onOpenChange={onOpenChange} docs={docs} onSelect={onSelect} />,
    );
    rerender(
      <SearchDialog open={true} onOpenChange={onOpenChange} docs={docs} onSelect={onSelect} />,
    );
    await waitFor(() => {
      expect(fetchMock.mock.calls.slice(callsAfterFirstIndex).map((c) => String(c[0]))).toEqual([
        './missing.md',
      ]);
    });
  });

  it('ignores stale index completion when docs list changes mid-fetch', async () => {
    const staleDeferred: { resolve?: (res: Response) => void } = {};
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url === './slow.md') {
        return new Promise<Response>((resolve) => {
          staleDeferred.resolve = resolve;
        });
      }
      if (url === './README.md') {
        return Promise.resolve(new Response('# Overview\nHome page.', { status: 200 }));
      }
      return Promise.resolve(new Response('# Fresh Doc\nUpdated content.', { status: 200 }));
    });

    const { rerender } = render(
      <SearchDialog
        open={true}
        onOpenChange={vi.fn()}
        docs={[{ title: 'Slow', filePath: 'slow.md', section: null }]}
        onSelect={vi.fn()}
      />,
    );
    expect(screen.getByText('Indexing documentation...')).toBeTruthy();
    await waitFor(() => {
      expect(staleDeferred.resolve).toBeDefined();
    });

    rerender(
      <SearchDialog
        open={true}
        onOpenChange={vi.fn()}
        docs={[{ title: 'Fresh Doc', filePath: 'fresh.md', section: null }]}
        onSelect={vi.fn()}
      />,
    );
    await waitFor(() => {
      expect(screen.getByRole('option', { name: /Fresh Doc/ })).toBeTruthy();
    });

    await act(async () => {
      staleDeferred.resolve?.(new Response('# Slow', { status: 200 }));
      await new Promise((resolve) => setTimeout(resolve, 0));
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(screen.getByRole('option', { name: /Fresh Doc/ })).toBeTruthy();
    expect(screen.queryByRole('option', { name: /Slow/ })).toBeNull();
  });
});

describe('DocView', () => {
  it('renders loading, error with Retry, ready doc with jump pills, IntersectionObserver, and link interception', async () => {
    const onRetry = vi.fn();
    const onNavigate = vi.fn();
    const onOpenMobileMenu = vi.fn();
    const onOpenSearch = vi.fn();
    const scrollIntoViewMock = vi.fn();
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      value: scrollIntoViewMock,
    });

    const { rerender } = render(
      <DocView
        state={{ status: 'loading', filePath: 'README.md' }}
        anchorId={null}
        theme="dark"
        onThemeChange={vi.fn()}
        onOpenMobileMenu={onOpenMobileMenu}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('status')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Open navigation menu' }));
    expect(onOpenMobileMenu).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: 'Search docs' }));
    expect(onOpenSearch).toHaveBeenCalledTimes(1);

    rerender(
      <DocView
        state={{ status: 'error', filePath: 'README.md', message: 'Boom' }}
        anchorId={null}
        theme="dark"
        onThemeChange={vi.fn()}
        onOpenMobileMenu={onOpenMobileMenu}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    const doc = parseMarkdownDocument(
      '# Title\n\n## Alpha\nSee [Arch](architecture.md) and [Ext](https://example.com).\n\n## Beta\n```\nplain\n```\n\n```go\npackage main\n```\n\n```mermaid\nflowchart LR\nA-->B\n```',
      'README.md',
    );
    rerender(
      <DocView
        state={{ status: 'ready', filePath: 'missing.md', doc, notFound: true }}
        anchorId="beta"
        theme="dark"
        onThemeChange={vi.fn()}
        onOpenMobileMenu={onOpenMobileMenu}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
        onRetry={onRetry}
      />,
    );

    expect(screen.getByText('404')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Copy go snippet' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Copy code snippet' })).toBeTruthy();
    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Mermaid diagram' })).toBeTruthy();
    });
    expect(scrollIntoViewMock).toHaveBeenCalled();

    // Exercise IntersectionObserver intersecting + non-intersecting transitions.
    const alphaEl = document.getElementById('alpha')!;
    const betaEl = document.getElementById('beta')!;
    const makeEntry = (target: HTMLElement, isIntersecting: boolean): IntersectionObserverEntry => ({
      isIntersecting,
      target,
      boundingClientRect: target.getBoundingClientRect(),
      intersectionRatio: isIntersecting ? 1 : 0,
      intersectionRect: target.getBoundingClientRect(),
      rootBounds: null,
      time: 0,
    });
    act(() => {
      ioCallback?.(
        [makeEntry(alphaEl, true), makeEntry(betaEl, false)],
        {} as IntersectionObserver,
      );
    });
    expect(screen.getByRole('button', { name: 'Alpha' }).getAttribute('aria-current')).toBe('true');

    // When no heading is intersecting, active section remains unchanged.
    act(() => {
      ioCallback?.([makeEntry(alphaEl, false)], {} as IntersectionObserver);
    });
    expect(screen.getByRole('button', { name: 'Alpha' }).getAttribute('aria-current')).toBe('true');

    fireEvent.click(screen.getByRole('button', { name: 'Alpha' }));
    expect(scrollIntoViewMock).toHaveBeenCalledTimes(2);

    // Clicking external links or non-link article elements does not trigger SPA navigation.
    onNavigate.mockClear();
    fireEvent.click(screen.getByRole('link', { name: 'Ext' }));
    fireEvent.click(alphaEl);
    expect(onNavigate).not.toHaveBeenCalled();

    const internalLink = screen.getByRole('link', { name: 'Arch' });
    fireEvent.click(internalLink);
    expect(onNavigate).toHaveBeenCalledWith('#/architecture');

    fireEvent.click(screen.getByRole('link', { name: 'Aerial Docs' }));
    expect(onNavigate).toHaveBeenCalledWith('#/');

    // Missing anchor target is ignored safely.
    rerender(
      <DocView
        state={{ status: 'ready', filePath: 'README.md', doc, notFound: false }}
        anchorId="does-not-exist"
        theme="dark"
        onThemeChange={vi.fn()}
        onOpenMobileMenu={onOpenMobileMenu}
        onOpenSearch={onOpenSearch}
        onNavigate={onNavigate}
        onRetry={onRetry}
      />,
    );
    expect(scrollIntoViewMock).toHaveBeenCalledTimes(2);
  });

  it('renders nested code and mermaid fences inside lists, preserves boolean attrs, and ignores spoofed placeholders', async () => {
    const doc = parseMarkdownDocument(
      [
        '- [x] Checked task with nested diagram:',
        '',
        '  ```mermaid',
        '  flowchart LR',
        '    X --> Y',
        '  ```',
        '',
        '- Nested code:',
        '',
        '  ```ts',
        '  const nested = 1;',
        '  ```',
        '',
        '<details open><summary>More</summary><p>Expanded body</p></details>',
        '',
        '<div data-doc-embed="spoofed">plain fallback</div>',
        '',
        '![EmptyAlt]()',
        '![Map](img/map.png)',
      ].join('\n'),
      'guide/index.md',
    );

    render(
      <DocView
        state={{ status: 'ready', filePath: 'guide/index.md', doc, notFound: false }}
        anchorId={null}
        theme="dark"
        onThemeChange={vi.fn()}
        onOpenMobileMenu={vi.fn()}
        onOpenSearch={vi.fn()}
        onNavigate={vi.fn()}
        onRetry={vi.fn()}
      />,
    );

    await waitFor(() => {
      const diagram = screen.getByRole('img', { name: 'Mermaid diagram' });
      expect(diagram.closest('li')).toBeTruthy();
    });
    const checkbox = screen.getByRole('checkbox') as HTMLInputElement;
    expect(checkbox.checked).toBe(true);
    expect(checkbox.disabled).toBe(true);
    const details = screen.getByText('More').closest('details') as HTMLDetailsElement;
    expect(details.open).toBe(true);
    const copyBtn = screen.getByRole('button', { name: 'Copy ts snippet' });
    expect(copyBtn.closest('li')).toBeTruthy();
    const fallback = screen.getByText('plain fallback');
    expect(fallback.getAttribute('data-doc-embed')).toBeNull();
    expect(screen.getByRole('img', { name: 'Map' }).getAttribute('src')).toBe('./guide/img/map.png');
  });
});
