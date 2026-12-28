import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

const mermaidInitMock = vi.fn();
const mermaidRenderMock = vi.fn();

vi.mock('mermaid', () => ({
  default: {
    initialize: (...args: unknown[]) => mermaidInitMock(...args),
    render: (...args: unknown[]) => mermaidRenderMock(...args),
  },
}));

class MockIntersectionObserver {
  observe = vi.fn();
  disconnect = vi.fn();
  unobserve = vi.fn();
  takeRecords = () => [];
  root = null;
  rootMargin = '';
  thresholds = [0];
}

beforeEach(() => {
  vi.stubGlobal('IntersectionObserver', MockIntersectionObserver);
  vi.stubGlobal('scrollTo', vi.fn());
  window.location.hash = '#/';
  document.documentElement.dataset.theme = 'dark';
  localStorage.clear();
  document.cookie = 'theme=; path=/; max-age=0';
  mermaidInitMock.mockReset();
  mermaidRenderMock.mockReset();
  mermaidRenderMock.mockResolvedValue({
    svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"></svg>',
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('App', () => {
  it('loads sidebar and README, supports hash routing, search shortcuts, mobile drawer, and theme changes', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url === './_sidebar.md') {
        return new Response(
          '* [Overview](README.md)\n* [Architecture](architecture.md)',
          { status: 200, headers: { 'content-type': 'text/markdown' } },
        );
      }
      if (url === './README.md') {
        return new Response('Welcome aboard without H1.\n\n## Intro\nHello.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './architecture.md') {
        return new Response(
          '# Architecture\n\n## Topology\n```mermaid\nflowchart LR\nA-->B\n```',
          { status: 200, headers: { 'content-type': 'text/markdown' } },
        );
      }
      return new Response('missing', { status: 404 });
    });

    render(<App />);

    await waitFor(() => {
      expect(screen.getByText('Welcome aboard without H1.')).toBeTruthy();
    });
    expect(document.title).toBe('Aerial Docs');
    expect(fetchMock).toHaveBeenCalledWith('./_sidebar.md', expect.anything());
    expect(fetchMock).toHaveBeenCalledWith('./README.md', expect.anything());
    expect(fetchMock).not.toHaveBeenCalledWith('./architecture.md', expect.anything());

    // Open mobile drawer.
    fireEvent.click(screen.getByRole('button', { name: 'Open navigation menu' }));
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Close navigation menu' }));

    // Navigate via sidebar link to architecture (which has a mermaid diagram).
    fireEvent.click(screen.getAllByRole('link', { name: 'Architecture' })[0]!);
    await waitFor(() => {
      expect(screen.getByRole('img', { name: 'Mermaid diagram' })).toBeTruthy();
    });
    expect(window.location.hash).toBe('#/architecture');
    expect(document.title).toBe('Architecture · Aerial Docs');

    // External data-theme mutation re-renders Mermaid with light theme.
    await act(async () => {
      document.documentElement.setAttribute('data-theme', 'light');
    });
    await waitFor(() => {
      expect(mermaidInitMock).toHaveBeenCalledWith(expect.objectContaining({ theme: 'default' }));
    });

    // Open search with '/' shortcut.
    fireEvent.keyDown(document, { key: '/' });
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Search documentation' })).toBeTruthy();
    });
    // Pressing '/' inside search input should not prevent default.
    const searchInput = screen.getByRole('searchbox', { name: 'Search docs' });
    expect(fireEvent.keyDown(searchInput, { key: '/' })).toBe(true);
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Search documentation' })).toBeNull();
    });

    // Ignored shortcuts must not prevent default or open the search dialog.
    expect(fireEvent.keyDown(document, { key: 'k', ctrlKey: true, altKey: true })).toBe(true);
    const area = document.createElement('textarea');
    document.body.appendChild(area);
    expect(fireEvent.keyDown(area, { key: '/' })).toBe(true);
    area.remove();
    const sel = document.createElement('select');
    document.body.appendChild(sel);
    expect(fireEvent.keyDown(sel, { key: '/' })).toBe(true);
    sel.remove();
    const editable = document.createElement('div');
    Object.defineProperty(editable, 'isContentEditable', { value: true });
    document.body.appendChild(editable);
    expect(fireEvent.keyDown(editable, { key: '/' })).toBe(true);
    editable.remove();
    expect(screen.queryByRole('dialog', { name: 'Search documentation' })).toBeNull();

    // Navigating to an anchor route does not reset scroll to top.
    const scrollSpy = vi.spyOn(window, 'scrollTo');
    scrollSpy.mockClear();
    fireEvent.click(screen.getByRole('link', { name: 'Link to section Topology' }));
    expect(window.location.hash).toBe('#/architecture?id=topology');
    expect(scrollSpy).not.toHaveBeenCalled();

    // Open search with Cmd+K and test mobile search button path.
    fireEvent.keyDown(document, { key: 'k', metaKey: true });
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Search documentation' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Close search' }));

    // Toggle theme via button inside header.
    fireEvent.click(screen.getByRole('button', { name: 'Switch to dark theme' }));
    await waitFor(() => {
      expect(document.documentElement.dataset.theme).toBe('dark');
    });

    // Click desktop sidebar search button and mobile search icon inside DocView header.
    const searchBtns = screen.getAllByRole('button', { name: 'Search docs' });
    fireEvent.click(searchBtns[0]!);
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Search documentation' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Close search' }));

    fireEvent.click(searchBtns[searchBtns.length - 1]!);
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Search documentation' })).toBeTruthy();
    });
  });

  it('falls back to _404.md on missing route and built-in 404 when _404.md is absent', async () => {
    window.location.hash = '#/does-not-exist';
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url === './_sidebar.md') {
        return new Response('* [Overview](README.md)', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      if (url === './_404.md') {
        return new Response('# Custom 404\nNot here.', {
          status: 200,
          headers: { 'content-type': 'text/markdown' },
        });
      }
      return new Response('missing', { status: 404 });
    });

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: /Custom 404/ })).toBeTruthy();
    });
    expect(screen.getByText('404')).toBeTruthy();

    fetchMock.mockImplementation(async () => new Response('missing', { status: 404 }));
    await act(async () => {
      window.location.hash = '#/still-missing';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: /404: Document Not Found/ })).toBeTruthy();
    });
  });

  it('shows error banner on HTTP failure and recovers on Retry', async () => {
    let attempts = 0;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url === './_sidebar.md') {
        return new Response('', { status: 404 });
      }
      attempts += 1;
      if (attempts === 1) {
        return new Response('server error', { status: 500 });
      }
      return new Response('# Recovered\nBack online.', {
        status: 200,
        headers: { 'content-type': 'text/markdown' },
      });
    });

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: /Recovered/ })).toBeTruthy();
    });
  });

  it('surfaces unexpected parse errors instead of hanging on the loading skeleton', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      if (String(input) === './_sidebar.md') {
        return new Response('', { status: 404 });
      }
      return new Response('# Boom', {
        status: 200,
        headers: { 'content-type': 'text/markdown' },
      });
    });
    vi.spyOn(globalThis.crypto, 'getRandomValues').mockImplementationOnce(() => {
      throw new Error('crypto unavailable');
    });

    const firstRender = render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(screen.getByText('crypto unavailable')).toBeTruthy();
    firstRender.unmount();

    // Non-Error rejection falls back to a friendly load error message.
    vi.spyOn(globalThis.crypto, 'getRandomValues').mockImplementationOnce(() => {
      throw 'non-error failure';
    });
    const secondRender = render(<App />);
    await waitFor(() => {
      expect(screen.getByText('Failed to load README.md')).toBeTruthy();
    });
    secondRender.unmount();

    // Deferred fetch rejecting with AbortError after unmount is ignored silently.
    const abortDeferred: { reject?: (reason: unknown) => void } = {};
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      if (String(input) === './_sidebar.md') {
        return Promise.resolve(new Response('', { status: 404 }));
      }
      return new Promise<Response>((_resolve, reject) => {
        abortDeferred.reject = reject;
      });
    });
    const thirdRender = render(<App />);
    await waitFor(() => {
      expect(abortDeferred.reject).toBeDefined();
    });
    document.title = 'SENTINEL_ABORT';
    thirdRender.unmount();
    abortDeferred.reject?.(new DOMException('aborted', 'AbortError'));
    await new Promise((resolve) => setTimeout(resolve, 0));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(document.title).toBe('SENTINEL_ABORT');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('ignores aborted fetches on unmount during primary and 404 fallback loads', async () => {
    const primaryDeferred: { resolve?: (res: Response) => void } = {};
    const sidebarDeferred: { resolve?: (res: Response) => void } = {};
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      if (String(input) === './_sidebar.md') {
        return new Promise<Response>((resolve) => {
          sidebarDeferred.resolve = resolve;
        });
      }
      return new Promise<Response>((resolve) => {
        primaryDeferred.resolve = resolve;
      });
    });

    const first = render(<App />);
    await waitFor(() => {
      expect(primaryDeferred.resolve).toBeDefined();
      expect(sidebarDeferred.resolve).toBeDefined();
    });
    first.unmount();
    document.title = 'SENTINEL_PRIMARY';
    sidebarDeferred.resolve?.(new Response('* [Late](late.md)', { status: 200 }));
    primaryDeferred.resolve?.(new Response('# Late', { status: 200 }));
    await new Promise((resolve) => setTimeout(resolve, 0));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(document.title).toBe('SENTINEL_PRIMARY');

    // Sidebar fetch rejecting with AbortError is ignored.
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      if (String(input) === './_sidebar.md') {
        return Promise.reject(new DOMException('aborted', 'AbortError'));
      }
      return Promise.resolve(new Response('# OK', { status: 200 }));
    });
    const abortedSidebar = render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: /OK/ })).toBeTruthy();
    });
    abortedSidebar.unmount();

    const fallbackDeferred: { resolve?: (res: Response) => void } = {};
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url === './_sidebar.md') {
        return Promise.resolve(new Response('', { status: 404 }));
      }
      if (url === './_404.md') {
        return new Promise<Response>((resolve) => {
          fallbackDeferred.resolve = resolve;
        });
      }
      return Promise.resolve(new Response('missing', { status: 404 }));
    });

    const second = render(<App />);
    await waitFor(() => {
      expect(fallbackDeferred.resolve).toBeDefined();
    });
    second.unmount();
    document.title = 'SENTINEL_FALLBACK';
    fallbackDeferred.resolve?.(new Response('# Late 404', { status: 200 }));
    await new Promise((resolve) => setTimeout(resolve, 0));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(document.title).toBe('SENTINEL_FALLBACK');
  });
});
