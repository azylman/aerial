import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { IndexView } from './IndexView';
import { ShellView } from './ShellView';

class FakeEventSource {
  static instances: FakeEventSource[] = [];
  readonly url: string;
  closed = false;
  private listeners = new Map<string, Set<EventListener>>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: EventListener): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(listener);
  }

  removeEventListener(type: string, listener: EventListener): void {
    this.listeners.get(type)?.delete(listener);
  }

  emit(type: string): void {
    const event = new Event(type);
    for (const listener of this.listeners.get(type) ?? []) {
      listener(event);
    }
  }

  close(): void {
    this.closed = true;
  }
}

beforeEach(() => {
  FakeEventSource.instances = [];
  vi.stubGlobal('EventSource', FakeEventSource);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('IndexView', () => {
  it('renders Storybook card and active previews, and refreshes on minute boundary when visible', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
    vi.setSystemTime(new Date('2026-12-27T12:00:30Z'));

    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          has_storybook: true,
          items: [
            {
              slug: 'active-demo',
              title: 'Active Demo',
              url: '/preview/active-demo/',
              created_at: '2026-12-27T11:55:00Z',
              expires_at: '2026-12-27T14:00:00Z',
            },
            {
              slug: 'expired-demo',
              title: 'Expired Demo',
              url: '/preview/expired-demo/',
              created_at: '2026-12-26T12:00:00Z',
              expires_at: '2026-12-27T11:59:00Z',
            },
          ],
        }),
        { status: 200 },
      ),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<IndexView />);
    expect(screen.getByText('Loading previews')).toBeTruthy();
    // Banner landmark (<header>) must be a sibling of <main>, never nested inside it.
    const banner = screen.getByRole('banner');
    const main = screen.getByRole('main');
    expect(main.contains(banner)).toBe(false);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByText('Component Library')).toBeTruthy();

    expect(screen.getByText('2 active')).toBeTruthy();
    expect(screen.getByText('Active Demo')).toBeTruthy();
    expect(screen.getByText('5m ago')).toBeTruthy();
    expect(screen.getByText('1h 59m left')).toBeTruthy();
    expect(screen.getByText('expired')).toBeTruthy();

    // Advance to the next minute boundary to update age badge.
    act(() => {
      vi.advanceTimersByTime(30_000);
    });
    expect(screen.getByText('6m ago')).toBeTruthy();

    // Visibility hidden pauses the minute timer; advancing past minute boundaries does not update badges.
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    act(() => {
      vi.advanceTimersByTime(125_000);
    });
    expect(screen.getByText('6m ago')).toBeTruthy();

    // Restoring visibility refreshes badges immediately without waiting for the next minute boundary.
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByText('8m ago')).toBeTruthy();
    expect(screen.getByText('1h 56m left')).toBeTruthy();
  });

  it('shows error banner on failure and retries successfully', async () => {
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce(new Response(JSON.stringify({ has_storybook: false, items: [] }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);

    render(<IndexView />);
    await waitFor(() => {
      expect(screen.getByRole('alert')).toBeTruthy();
    });
    expect(screen.getByText('network down')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('No active previews')).toBeTruthy();
    });
    expect(screen.queryByText('Component Library')).toBeNull();
  });

  it('handles non-Error rejection message', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValueOnce('string boom'));
    render(<IndexView />);
    await waitFor(() => {
      expect(screen.getByText('Failed to load previews')).toBeTruthy();
    });
  });

  it('falls back to neutral labels when timestamps are blank', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            has_storybook: false,
            items: [{ slug: 'bare', title: 'Bare', url: '/preview/bare/', created_at: '', expires_at: '' }],
          }),
          { status: 200 },
        ),
      ),
    );
    render(<IndexView />);
    await waitFor(() => {
      expect(screen.getByText('unknown')).toBeTruthy();
      expect(screen.getByText('active')).toBeTruthy();
    });
  });
});

describe('ShellView', () => {
  const detailPayload = {
    slug: 'demo',
    title: 'Demo Mockup',
    app_url: '/preview/demo/app/',
    pick_url: '/preview/demo/pick',
    events_url: '/preview/demo/events',
    created_at: '2026-12-27T12:00:00Z',
    expires_at: new Date(Date.now() + 2 * 3600_000).toISOString(),
  };

  it('renders sandboxed iframe, handles SSE reload, and posts verified pick messages', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(JSON.stringify(detailPayload), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ option_id: 'opt-a' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'bad' }), { status: 500 }))
      .mockRejectedValueOnce(new Error('offline'));
    vi.stubGlobal('fetch', fetchMock);

    const { unmount } = render(<ShellView slug="demo" />);
    expect(screen.getByText('Loading preview…')).toBeTruthy();
    expect(screen.getByRole('main')).toBeTruthy();
    // Persistent live region is mounted before any pick banner arrives.
    const initialLiveRegions = screen.getAllByRole('status');
    expect(initialLiveRegions.some((el) => el.getAttribute('aria-atomic') === 'true')).toBe(true);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Demo Mockup' })).toBeTruthy();
    });

    const frame = screen.getByTitle('Demo Mockup') as HTMLIFrameElement;
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts allow-forms');
    expect(frame.getAttribute('src')).toBe('/preview/demo/app/');

    // SSE open, error, reload events (wait for passive useEffect after commit).
    await waitFor(() => {
      expect(FakeEventSource.instances).toHaveLength(1);
    });
    const source = FakeEventSource.instances[0]!;
    expect(source.url).toBe('/preview/demo/events');

    act(() => {
      source.emit('open');
    });
    const liveBadge = screen.getByText(
      (_content, element) =>
        element?.getAttribute('data-tone') === 'ok' &&
        element.textContent === 'Live reload status: Live',
    );
    expect(liveBadge.getAttribute('aria-label')).toBeNull();

    act(() => {
      source.emit('error');
    });
    expect(
      screen.getByText(
        (_content, element) =>
          element?.getAttribute('data-tone') === 'warn' &&
          element.textContent === 'Live reload status: Reconnecting',
      ),
    ).toBeTruthy();

    act(() => {
      source.emit('reload');
    });
    expect(frame.getAttribute('src')).toMatch(/^\/preview\/demo\/app\/\?v=\d+$/);

    // Define a fake contentWindow for postMessage source matching.
    const fakeWin = {} as Window;
    Object.defineProperty(frame, 'contentWindow', { configurable: true, value: fakeWin });

    // Ignored messages: wrong source, wrong origin, invalid payload.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: null,
          data: { type: 'preview:pick', option_id: 'ignored' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'https://evil.example',
          source: fakeWin,
          data: { type: 'preview:pick', option_id: 'ignored' },
        }),
      );
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: fakeWin,
          data: { type: 'not-a-pick' },
        }),
      );
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // Valid pick succeeds and shows dismissible ok banner.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: fakeWin,
          data: { type: 'preview:pick', option_id: 'opt-a', label: 'Option A', note: 'nice' },
        }),
      );
    });
    await waitFor(() => {
      expect(screen.getByText('Saved: Option A')).toBeTruthy();
    });
    const okRegion = screen.getByText('Saved: Option A').closest('[aria-atomic="true"]');
    expect(okRegion?.getAttribute('role')).toBe('status');
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss pick status' }));
    expect(screen.queryByText('Saved: Option A')).toBeNull();

    // HTTP error displays status code.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: fakeWin,
          data: { type: 'preview:pick', option_id: 'opt-b' },
        }),
      );
    });
    await waitFor(() => {
      expect(screen.getByText('Pick failed (500)')).toBeTruthy();
    });
    const errRegion = screen.getByText('Pick failed (500)').closest('[aria-atomic="true"]');
    expect(errRegion?.getAttribute('role')).toBe('alert');

    // Network error displays generic failure.
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          origin: 'null',
          source: fakeWin,
          data: { type: 'preview:pick', option_id: 'opt-c' },
        }),
      );
    });
    await waitFor(() => {
      expect(screen.getByText('Pick failed')).toBeTruthy();
    });

    unmount();
    expect(source.closed).toBe(true);
  });

  it('renders clear error banners for 400, 404, 410, and retryable errors', async () => {
    const cases: Array<{ status: number; expected: string }> = [
      { status: 400, expected: 'Invalid preview slug.' },
      { status: 404, expected: 'Preview not found.' },
      { status: 410, expected: 'This preview has expired.' },
    ];
    for (const tc of cases) {
      vi.stubGlobal(
        'fetch',
        vi.fn().mockResolvedValueOnce(new Response(JSON.stringify({ error: 'nope' }), { status: tc.status })),
      );
      render(<ShellView slug="missing" />);
      await waitFor(() => {
        expect(screen.getByText(tc.expected)).toBeTruthy();
      });
      expect(screen.getByRole('link', { name: 'Back to Previews' }).getAttribute('href')).toBe('/preview/');
      cleanup();
    }

    // Retryable 500 error shows Retry button and recovers.
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'server err' }), { status: 500 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...detailPayload, expires_at: '' }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    render(<ShellView slug="demo" />);
    await waitFor(() => {
      expect(screen.getByText('server err')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Demo Mockup' })).toBeTruthy();
    });
    expect(screen.getByText('active')).toBeTruthy();
  });

  it('handles non-ApiError load failure and missing EventSource cleanly', async () => {
    vi.stubGlobal('EventSource', undefined);
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('load failed'))
      .mockRejectedValueOnce('string error')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ ...detailPayload, app_url: '/preview/demo/app/?embed=1' }),
          { status: 200 },
        ),
      );
    vi.stubGlobal('fetch', fetchMock);
    render(<ShellView slug="demo" />);
    await waitFor(() => {
      expect(screen.getByText('load failed')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('Failed to load preview.')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByTitle('Demo Mockup').getAttribute('src')).toBe('/preview/demo/app/?embed=1');
    });
  });

  it('aborts in-flight fetch on unmount and displays expired TTL badge', async () => {
    let capturedSignal: AbortSignal | undefined;
    let resolveFetch: ((value: Response) => void) | undefined;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
        capturedSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolveFetch = resolve;
        });
      }),
    );

    const { unmount } = render(<ShellView slug="demo" />);
    unmount();
    expect(capturedSignal?.aborted).toBe(true);
    await act(async () => {
      resolveFetch?.(new Response(JSON.stringify(detailPayload), { status: 200 }));
      await Promise.resolve();
    });

    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValueOnce(
        new Response(
          JSON.stringify({ ...detailPayload, expires_at: new Date(Date.now() - 60_000).toISOString() }),
          { status: 200 },
        ),
      ),
    );
    render(<ShellView slug="demo" />);
    await waitFor(() => {
      expect(screen.getByText('expired')).toBeTruthy();
    });
  });

  it('refreshes remaining-time badge on minute boundary when visible and resumes immediately after tab unhides', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
    vi.setSystemTime(new Date('2026-12-27T12:00:30Z'));
    const hiddenDescriptor = Object.getOwnPropertyDescriptor(document, 'hidden');

    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            ...detailPayload,
            expires_at: '2026-12-27T14:00:30Z',
          }),
          { status: 200 },
        ),
      ),
    );

    try {
      render(<ShellView slug="demo" />);
      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(screen.getByText('2h 0m left')).toBeTruthy();

      // Crossing the minute boundary refreshes the remaining-time badge.
      act(() => {
        vi.advanceTimersByTime(30_000);
      });
      expect(screen.getByText('1h 59m left')).toBeTruthy();

      // Hiding the tab pauses the minute timer.
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      act(() => {
        vi.advanceTimersByTime(125_000);
      });
      expect(screen.getByText('1h 59m left')).toBeTruthy();

      // Making the tab visible again refreshes immediately without waiting for the next minute boundary.
      Object.defineProperty(document, 'hidden', { configurable: true, value: false });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(screen.getByText('1h 57m left')).toBeTruthy();
    } finally {
      if (hiddenDescriptor) {
        Object.defineProperty(document, 'hidden', hiddenDescriptor);
      } else {
        Reflect.deleteProperty(document, 'hidden');
      }
    }
  });
});
