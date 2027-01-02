import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { StartpageConfigResponse, StartpageWidgetsResponse } from '../../api/startpage';
import { useConsoleStore } from '../../store/store';
import { StartpageApp } from './StartpageApp';

const SAMPLE_CONFIG: StartpageConfigResponse = {
  title: 'Zylman Lab',
  weather_enabled: true,
  groups: [
    {
      name: 'Infra',
      order: 1,
      columns: 3,
      items: [
        {
          id: 'console',
          name: 'Aerial Console',
          href: '/console/',
          description: 'Cluster operations',
          has_health: true,
          widget_type: 'json_api',
        },
        {
          id: 'grafana',
          name: 'Grafana',
          href: 'https://grafana.example.test',
          description: 'Metrics dashboards',
          has_health: true,
        },
      ],
    },
  ],
  bookmarks: [
    {
      name: 'Docs',
      order: 1,
      items: [{ name: 'Runbooks', href: '/docs/runbooks/', icon: 'docs' }],
    },
  ],
};

const SAMPLE_WIDGETS: StartpageWidgetsResponse = {
  fetched_at: '2026-12-27T18:00:00Z',
  weather: {
    status: 'ok',
    temperature: 63,
    apparent_temperature: 61,
    temp_high: 69,
    temp_low: 50,
    wind_speed: 8,
    weather_code: 1,
    condition: 'Clear',
    units: 'imperial',
  },
  health: {
    console: { status: 'up', latency_ms: 12 },
    grafana: { status: 'up', latency_ms: 24 },
  },
  widgets: {
    console: {
      type: 'json_api',
      status: 'ok',
      rows: [{ label: 'QPS', value: '42' }],
    },
  },
};

let testClock = Date.UTC(2026, 11, 29);

describe('StartpageApp', () => {
  beforeEach(() => {
    vi.stubGlobal('matchMedia', undefined);
    window.localStorage.clear();
    document.cookie = 'theme=; path=/; max-age=0';
    delete document.documentElement.dataset.theme;
    document.documentElement.style.colorScheme = '';
    document.title = 'AERIAL // CONSOLE';
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
    window.history.replaceState(null, '', '/');
    testClock += 3_600_000;
    vi.useFakeTimers({ now: testClock, toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] });
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) =>
        Promise.resolve(
          new Response(JSON.stringify(url === '/api/startpage' ? SAMPLE_CONFIG : SAMPLE_WIDGETS), { status: 200 }),
        ),
      ),
    );
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('renders sticky bar header with default Aerial title, search bar, ThemeToggle, and zero Console chrome', () => {
    const { container } = render(<StartpageApp />);
    expect(container.firstElementChild?.className).toContain('min-h-dvh');
    expect(container.firstElementChild?.className).not.toContain('min-h-screen');
    expect(container.firstElementChild?.className).toContain('safe-pb');
    const header = screen.getByRole('banner');
    expect(header.getAttribute('data-slot')).toBe('app-header');
    expect(header.parentElement?.className ?? '').not.toMatch(/(?:^|\s)(?:max-md:)?pt-/);
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Aerial');
    expect(document.title).toBe('Aerial');
    expect(document.querySelector('svg[data-variant="gradient"][data-size="sm"]')).not.toBeNull();
    expect(screen.getByRole('searchbox', { name: 'Search services and bookmarks' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Refresh' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.queryByRole('tab')).toBeNull();
    expect(screen.queryByLabelText('Agent Selector')).toBeNull();
    expect(screen.queryByText('Ready')).toBeNull();
    expect(screen.getByRole('button', { name: 'Switch to light theme' })).toBeTruthy();
  });

  it('syncs document.title, renders weather, up-count, and Refresh once in the top bar, and refreshes data', async () => {
    const fetchMock = vi.fn((url: string) =>
      Promise.resolve(
        new Response(JSON.stringify(url === '/api/startpage' ? SAMPLE_CONFIG : SAMPLE_WIDGETS), { status: 200 }),
      ),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<StartpageApp />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Zylman Lab');
    expect(document.title).toBe('Zylman Lab');
    expect(screen.getAllByLabelText('Current weather')).toHaveLength(1);
    expect(screen.getByRole('status', { name: '2 of 2 monitored services healthy' }).textContent).toContain('2/2 up');
    expect(screen.getAllByRole('button', { name: 'Refresh' })).toHaveLength(1);
    expect(screen.queryByRole('heading', { level: 2, name: 'Zylman Lab' })).toBeNull();
    expect(screen.getByText('Aerial Console')).toBeTruthy();
    expect(screen.getByText('Grafana')).toBeTruthy();

    // Verify partial and zero healthy up-count indicator tones.
    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        ...SAMPLE_WIDGETS,
        health: {
          console: { status: 'up', latency_ms: 12 },
          grafana: { status: 'down', latency_ms: 200 },
        },
      }),
    );
    const partialBadge = screen.getByRole('status', { name: '1 of 2 monitored services healthy' });
    expect(partialBadge.textContent).toContain('1/2 up');
    expect(partialBadge.getAttribute('data-tone')).toBe('warn');

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        ...SAMPLE_WIDGETS,
        health: {
          console: { status: 'down', latency_ms: 12 },
          grafana: { status: 'down', latency_ms: 200 },
        },
      }),
    );
    const downBadge = screen.getByRole('status', { name: '0 of 2 monitored services healthy' });
    expect(downBadge.textContent).toContain('0/2 up');
    expect(downBadge.getAttribute('data-tone')).toBe('danger');

    // No health-monitored cards hides the indicator completely.
    act(() =>
      useConsoleStore.getState().setStartpageConfig({
        ...SAMPLE_CONFIG,
        groups: [
          {
            name: 'Infra',
            order: 1,
            columns: 3,
            items: [{ id: 'plain', name: 'Plain', href: '/plain/', has_health: false }],
          },
        ],
      }),
    );
    expect(screen.queryByLabelText(/monitored services healthy/)).toBeNull();

    const callsBefore = fetchMock.mock.calls.length;
    testClock += 5_000;
    vi.setSystemTime(testClock);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(fetchMock.mock.calls.length).toBeGreaterThan(callsBefore);
    expect(fetchMock.mock.calls.every(([url]) => String(url).startsWith('/api/startpage'))).toBe(true);
  });

  it('focuses search on /, ignores / in inputs or with modifiers, filters live, and clears on Escape or button', async () => {
    render(<StartpageApp />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    const input = screen.getByRole('searchbox', { name: 'Search services and bookmarks' }) as HTMLInputElement;
    expect(document.activeElement).not.toBe(input);

    // Ctrl+/ does not hijack focus.
    fireEvent.keyDown(window, { key: '/', ctrlKey: true });
    expect(document.activeElement).not.toBe(input);

    // Plain / focuses the search input.
    fireEvent.keyDown(window, { key: '/' });
    expect(document.activeElement).toBe(input);

    // Typing / inside an editable input is not intercepted.
    const slashEvent = new KeyboardEvent('keydown', { key: '/', cancelable: true, bubbles: true });
    input.dispatchEvent(slashEvent);
    expect(slashEvent.defaultPrevented).toBe(false);

    // Typing / inside a contentEditable element is not intercepted.
    const editable = document.createElement('div');
    editable.setAttribute('contenteditable', 'true');
    Object.defineProperty(editable, 'isContentEditable', { value: true });
    document.body.appendChild(editable);
    input.blur();
    const ceEvent = new KeyboardEvent('keydown', { key: '/', cancelable: true, bubbles: true });
    editable.dispatchEvent(ceEvent);
    expect(ceEvent.defaultPrevented).toBe(false);
    expect(document.activeElement).not.toBe(input);
    editable.remove();

    // Events dispatched on window (non-HTMLElement target) still focus the search box.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '/', cancelable: true }));
    expect(document.activeElement).toBe(input);

    // Typing filters widget cards, tiles, and bookmarks live.
    fireEvent.change(input, { target: { value: 'graf' } });
    expect(screen.getByText('Grafana')).toBeTruthy();
    expect(screen.queryByText('Aerial Console')).toBeNull();
    expect(screen.queryByText('Runbooks')).toBeNull();

    // Clear button resets query and retains focus.
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(input.value).toBe('');
    expect(document.activeElement).toBe(input);
    expect(screen.getByText('Aerial Console')).toBeTruthy();
    expect(screen.getByText('Runbooks')).toBeTruthy();

    // Escape clears query and blurs input.
    fireEvent.change(input, { target: { value: 'runbooks' } });
    expect(screen.getByText('Runbooks')).toBeTruthy();
    expect(screen.queryByText('Grafana')).toBeNull();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(input.value).toBe('runbooks');
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input.value).toBe('');
    expect(document.activeElement).not.toBe(input);
    expect(screen.getByText('Grafana')).toBeTruthy();
  });
});
