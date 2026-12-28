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
        },
      ],
    },
  ],
  bookmarks: [],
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
  },
  widgets: {},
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

  it('renders standalone header with default Aerial title, ThemeToggle, and zero Console chrome', () => {
    render(<StartpageApp />);
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Aerial');
    expect(document.title).toBe('Aerial');
    expect(document.querySelector('.brand-badge')).not.toBeNull();
    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.queryByRole('tab')).toBeNull();
    expect(screen.queryByLabelText('Agent Selector')).toBeNull();
    expect(screen.queryByText('Ready')).toBeNull();
    expect(screen.queryByRole('heading', { level: 2 })).toBeNull();

    const toggle = screen.getByRole('button', { name: 'Switch to light theme' });
    act(() => toggle.click());
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(toggle.getAttribute('aria-label')).toBe('Switch to dark theme');
  });

  it('syncs document.title, renders weather and Refresh once in the top bar, and refreshes data', async () => {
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
    expect(screen.getAllByRole('button', { name: 'Refresh' })).toHaveLength(1);
    expect(screen.queryByRole('heading', { level: 2, name: 'Zylman Lab' })).toBeNull();
    expect(screen.getByText('Aerial Console')).toBeTruthy();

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
});
