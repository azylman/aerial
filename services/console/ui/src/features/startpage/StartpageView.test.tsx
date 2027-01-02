import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  fetchStartpageConfig,
  fetchStartpageWidgets,
  isExternalHref,
  isSafeStartpageHref,
  parseStartpageConfig,
  parseStartpageWidgets,
  type StartpageCard,
  type StartpageConfigResponse,
  type StartpageWidgetsResponse,
} from '../../api/startpage';
import { TabActiveContext } from '../../hooks/useTabActive';
import { useConsoleStore } from '../../store/store';
import { GlanceShimWidget } from './GlanceShimWidget';
import { resolveStartpageIconName } from './icons';
import { ServiceCard } from './ServiceCard';
import { StartpageView } from './StartpageView';

const SAMPLE_CONFIG: StartpageConfigResponse = {
  title: 'Homelab Hub',
  weather_enabled: true,
  groups: [
    {
      name: 'Aerial Core',
      order: 1,
      columns: 3,
      items: [
        {
          id: 'core-console',
          name: 'Aerial Console',
          href: '/console/',
          icon: 'console',
          description: 'Cluster telemetry and builds',
          has_health: true,
          widget_type: 'json_api',
          refresh_seconds: 30,
        },
        {
          id: 'core-ha',
          name: 'Home Assistant',
          href: 'https://ha.example.test',
          icon: 'mdi-home-assistant.svg',
          description: 'Smart home automation',
          has_health: true,
          widget_type: 'homeassistant',
        },
        {
          id: 'core-glance',
          name: 'Custom Feed',
          href: 'https://feed.example.test',
          icon: 'unknown-icon-name',
          has_health: false,
          widget_type: 'glance_custom_api',
        },
      ],
    },
    {
      name: 'Empty Group',
      order: 2,
      columns: 2,
      items: [],
    },
  ],
  bookmarks: [
    {
      name: 'Docs',
      order: 1,
      items: [
        { name: 'Architecture', href: '/docs/', icon: 'docs', description: 'System docs' },
        { name: 'Status', href: 'https://status.example.test', abbr: 'ST' },
        { name: 'Plain Link', href: '/plain/' },
      ],
    },
    {
      name: 'Empty Bookmarks',
      order: 2,
      items: [],
    },
  ],
};

const SAMPLE_WIDGETS: StartpageWidgetsResponse = {
  fetched_at: '2026-12-27T18:00:00Z',
  weather: {
    status: 'ok',
    temperature: 62.4,
    apparent_temperature: 60.1,
    temp_high: 68.0,
    temp_low: 51.2,
    wind_speed: 9.4,
    weather_code: 1,
    condition: 'Partly cloudy',
    units: 'imperial',
  },
  health: {
    'core-console': { status: 'up', status_code: 200, latency_ms: 14 },
    'core-ha': { status: 'down', status_code: 503, latency_ms: 210, error: 'unreachable' },
  },
  widgets: {
    'core-console': {
      type: 'json_api',
      status: 'ok',
      rows: [
        { label: 'CPU', value: '24%', tone: 'ok' },
        { label: 'Mem', value: '78%', tone: 'warn' },
        { label: 'Disk', value: '95%', tone: 'crit' },
        { label: 'Mode', value: 'Active', tone: 'info' },
        { label: 'Role', value: 'Primary', tone: 'accent' },
        { label: 'Empty', value: '' },
      ],
    },
    'core-ha': {
      type: 'homeassistant',
      status: 'error',
      error: 'auth failed',
    },
    'core-glance': {
      type: 'glance_custom_api',
      status: 'ok',
      html: '<ul class="list list-gap-4"><li class="flex items-center justify-between"><span class="size-h5 color-highlight text-truncate">Node A</span><span class="color-positive">OK</span></li></ul>',
    },
  },
};

function stubVisibility(hidden: boolean): void {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true });
}

describe('startpage API helpers and Postel parsers', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', '/');
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it.each([
    { href: '/console/', safe: true, external: false },
    { href: 'https://example.test/app', safe: true, external: true },
    { href: 'http://internal.test:8080', safe: true, external: true },
    { href: '//evil.example.test', safe: false, external: false },
    { href: '/\\evil.example.test', safe: false, external: false },
    { href: 'javascript:alert(1)', safe: false, external: false },
    { href: 'data:text/html,<script>', safe: false, external: false },
    { href: 'https://', safe: false, external: true },
    { href: 'not-a-url', safe: false, external: false },
    { href: '/bad\npath', safe: false, external: false },
    { href: '   ', safe: false, external: false },
  ])('validates href $href', ({ href, safe, external }) => {
    expect(isSafeStartpageHref(href)).toBe(safe);
    expect(isExternalHref(href)).toBe(external);
  });

  it('rejects malformed top-level config payloads', () => {
    expect(() => parseStartpageConfig(null)).toThrow('Invalid startpage config response payload');
    expect(() => parseStartpageConfig([])).toThrow('Invalid startpage config response payload');
    expect(() => parseStartpageConfig('bad')).toThrow('Invalid startpage config response payload');
  });

  it('normalizes valid config and drops only malformed or unsafe entries', () => {
    const parsed = parseStartpageConfig({
      title: '  ',
      weather_enabled: true,
      extra_field: 'ignored',
      groups: [
        null,
        { name: '' },
        {
          name: 'Core',
          order: 2,
          columns: 99,
          items: [
            null,
            { id: 42, name: 'Numeric ID', href: '/num/', has_health: true, refresh_seconds: 15.4 },
            { id: 'bad-href', name: 'Unsafe', href: 'javascript:void(0)' },
            { id: '', name: 'Missing ID', href: '/missing/' },
            { id: null, name: 'Null ID', href: '/null-id/' },
            { id: 'no-opts', name: 'Minimal', href: 'https://min.test', refresh_seconds: -5, icon: null, description: '' },
          ],
        },
        { name: 'DefaultCols', items: 'not-an-array' },
      ],
      bookmarks: [
        null,
        { name: '' },
        {
          name: 'Links',
          order: 1,
          items: [
            null,
            { name: 'Good', href: 'https://good.test', abbr: 'GD', icon: 'git', description: 'Repo' },
            { name: 'Bad', href: '//evil.test' },
          ],
        },
        { name: 'EmptyBm', items: null },
      ],
    });

    expect(parsed.title).toBe('Aerial');
    expect(parsed.weather_enabled).toBe(true);
    expect(parsed.groups).toHaveLength(2);
    expect(parsed.groups[0]?.columns).toBe(4);
    expect(parsed.groups[0]?.items).toEqual([
      { id: '42', name: 'Numeric ID', href: '/num/', has_health: true, refresh_seconds: 15 },
      { id: 'no-opts', name: 'Minimal', href: 'https://min.test', has_health: false },
    ]);
    expect(parsed.groups[1]).toEqual({ name: 'DefaultCols', order: 0, columns: 3, items: [] });
    expect(parsed.bookmarks).toEqual([
      {
        name: 'Links',
        order: 1,
        items: [{ name: 'Good', href: 'https://good.test', abbr: 'GD', icon: 'git', description: 'Repo' }],
      },
      { name: 'EmptyBm', order: 0, items: [] },
    ]);
  });

  it('defaults omitted config arrays to empty', () => {
    expect(parseStartpageConfig({})).toEqual({
      title: 'Aerial',
      weather_enabled: false,
      groups: [],
      bookmarks: [],
    });
  });

  it('rejects malformed top-level widgets payloads', () => {
    expect(() => parseStartpageWidgets(null)).toThrow('Invalid startpage widgets response payload');
    expect(() => parseStartpageWidgets(123)).toThrow('Invalid startpage widgets response payload');
  });

  it('normalizes valid widgets payload and drops malformed map entries', () => {
    const parsed = parseStartpageWidgets({
      fetched_at: '2026-12-27T18:00:00Z',
      weather: {
        status: 'ok',
        temperature: 64.2,
        apparent_temperature: 63.5,
        temp_high: 71,
        temp_low: 53,
        wind_speed: 8,
        weather_code: 0,
        condition: 'Clear',
        units: 'imperial',
      },
      health: {
        ok: { status: 'up', status_code: 200, latency_ms: 12.6 },
        neg: { status: 'down', latency_ms: -4, error: 'timeout' },
        bad1: null,
        bad2: {},
      },
      widgets: {
        num: {
          type: 'json_api',
          status: 'ok',
          rows: [
            null,
            { label: '' },
            { label: 'Count', value: 7, tone: 'ok' },
            { label: 'Blank', value: null },
          ],
        },
        glance: { type: 'glance_custom_api', status: 'ok', html: '<p>Hi</p>' },
        err: { type: 'qnap', status: 'error', error: 'auth rejected' },
        bad1: null,
        bad2: { type: 'json_api' },
      },
    });

    expect(parsed.weather?.units).toBe('imperial');
    expect(parsed.health).toEqual({
      ok: { status: 'up', status_code: 200, latency_ms: 13 },
      neg: { status: 'down', latency_ms: 0, error: 'timeout' },
    });
    expect(parsed.widgets).toEqual({
      num: {
        type: 'json_api',
        status: 'ok',
        rows: [
          { label: 'Count', value: '7', tone: 'ok' },
          { label: 'Blank', value: '' },
        ],
      },
      glance: { type: 'glance_custom_api', status: 'ok', html: '<p>Hi</p>' },
      err: { type: 'qnap', status: 'error', error: 'auth rejected' },
    });

    expect(parseStartpageWidgets({ weather: { condition: 'Missing status' } })).toEqual({
      fetched_at: '',
      health: {},
      widgets: {},
    });
  });

  it('fetches config and widgets using apiBase() and surfaces API errors', async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        urls.push(url);
        if (url.endsWith('/widgets')) {
          return Promise.resolve(new Response(JSON.stringify(SAMPLE_WIDGETS), { status: 200 }));
        }
        return Promise.resolve(new Response(JSON.stringify(SAMPLE_CONFIG), { status: 200 }));
      }),
    );

    window.history.replaceState(null, '', '/console/');
    const signal = new AbortController().signal;
    const cfg = await fetchStartpageConfig(signal);
    const widgets = await fetchStartpageWidgets(signal);
    expect(urls).toEqual(['/console/api/startpage', '/console/api/startpage/widgets']);
    expect(cfg.title).toBe('Homelab Hub');
    expect(widgets.weather?.condition).toBe('Partly cloudy');

    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url.endsWith('/widgets')) return Promise.resolve(new Response('bad gateway', { status: 502 }));
        return Promise.resolve(new Response('{"error":"config unreadable"}', { status: 500 }));
      }),
    );
    await expect(fetchStartpageConfig(signal)).rejects.toThrow('config unreadable');
    await expect(fetchStartpageWidgets(signal)).rejects.toThrow('HTTP 502');
  });
});

describe('icons registry and GlanceShimWidget', () => {
  afterEach(cleanup);

  it('resolves aliases, strips extensions/prefixes, and falls back to default', () => {
    const def = resolveStartpageIconName();
    const ha = resolveStartpageIconName('mdi-home-assistant.svg');
    const grafana = resolveStartpageIconName('si-grafana.png');
    expect(ha).not.toBe(def);
    expect(ha).toBe(resolveStartpageIconName('home'));
    expect(grafana).not.toBe(def);
    expect(grafana).toBe(resolveStartpageIconName('metrics'));
    expect(resolveStartpageIconName('nonexistent')).toBe(def);
    const distinct = [
      'cloud',
      'globe',
      'database',
      'kubernetes',
      'server',
      'storage',
      'camera',
      'photos',
      'media',
      'music',
    ].map((name) => resolveStartpageIconName(name));
    expect(new Set(distinct).size).toBe(distinct.length);
    expect(distinct).not.toContain(def);
  });

  it('handles loading, empty, error, blank html, and transformed html with inline styles and SVG', () => {
    const { rerender, container } = render(<GlanceShimWidget widget={null} loading={true} />);
    expect(screen.getByRole('status').textContent).toContain('Loading custom widget');

    rerender(<GlanceShimWidget widget={null} loading={false} />);
    expect(screen.getByText('No widget data')).toBeTruthy();

    rerender(<GlanceShimWidget widget={{ type: 'glance_custom_api', status: 'error' }} loading={false} />);
    expect(screen.getByRole('alert').textContent).toBe('Widget unavailable');

    rerender(<GlanceShimWidget widget={{ type: 'glance_custom_api', status: 'error', error: 'template failed' }} loading={false} />);
    expect(screen.getByRole('alert').textContent).toBe('template failed');

    rerender(<GlanceShimWidget widget={{ type: 'glance_custom_api', status: 'ok', html: '   ' }} loading={false} />);
    expect(screen.getByText('No widget output')).toBeTruthy();

    rerender(<GlanceShimWidget widget={{ type: 'glance_custom_api', status: 'ok' }} loading={false} />);
    expect(screen.getByText('No widget output')).toBeTruthy();

    rerender(
      <GlanceShimWidget
        widget={{
          type: 'glance_custom_api',
          status: 'ok',
          html: '<div class="size-h3 color-primary" style="display: grid; margin-left: auto;"><svg class="monitor-site-icon flat-icon" viewBox="0 0 24 24"><path d="M12 0"></path></svg>Hello</div>',
        }}
        loading={false}
      />,
    );
    const root = container.querySelector('.glance-shim .size-h3.color-primary');
    expect(root?.textContent).toBe('Hello');
    expect(root?.getAttribute('style')).toBe('display: grid; margin-left: auto;');
    expect(root?.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 24 24');
    const shim = container.querySelector('.glance-shim');
    expect(shim?.className).toContain('overflow-x-auto');
    expect(shim?.className).toContain('overscroll-contain');
  });
});

describe('ServiceCard states', () => {
  beforeEach(() => {
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  });
  afterEach(cleanup);

  it('renders loading spinner, condensed red/green health dots with tooltips, empty rows, and minimal card', () => {
    const card: StartpageCard = {
      id: 'c1',
      name: 'Service One',
      href: '/one/',
      has_health: true,
      widget_type: 'json_api',
    };

    const { rerender } = render(<ServiceCard card={card} />);
    expect(screen.getByText('Checking Service One health')).toBeTruthy();
    expect(screen.getByText('Loading widget data')).toBeTruthy();
    expect(within(screen.getByRole('link', { name: 'Service One' })).queryByRole('status')).toBeNull();

    act(() => useConsoleStore.getState().failStartpageWidgets('down'));
    const unavailableDot = screen.getByRole('status', { name: 'Service One: unavailable' });
    expect(unavailableDot.getAttribute('title')).toBe('Service One: unavailable');
    expect(unavailableDot.className).toContain('bg-danger');
    expect(unavailableDot.className).not.toContain('z-[var(--ae-z-sticky)]');
    expect(unavailableDot.parentElement?.className).toContain('z-[var(--ae-z-sticky)]');
    expect(unavailableDot.textContent).toBe('');
    expect(screen.getByText('No widget data')).toBeTruthy();

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: '',
        health: { c1: { status: 'degraded', latency_ms: 88 } },
        widgets: { c1: { type: 'json_api', status: 'ok' } },
      }),
    );
    const degradedDot = screen.getByRole('status', { name: 'Service One: degraded (88ms)' });
    expect(degradedDot.getAttribute('title')).toBe('Service One: degraded (88ms)');
    expect(degradedDot.className).toContain('bg-danger');
    expect(screen.getByText('No metrics reported')).toBeTruthy();

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: '',
        health: { c1: { status: 'down', status_code: 503, latency_ms: 12 } },
        widgets: { c1: { type: 'json_api', status: 'ok' } },
      }),
    );
    const httpErrorDot = screen.getByRole('status', { name: 'Service One: down 503 (12ms)' });
    expect(httpErrorDot.className).toContain('bg-danger');

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: '',
        health: { c1: { status: 'up', latency_ms: 21 } },
        widgets: { c1: { type: 'json_api', status: 'error' } },
      }),
    );
    const healthyDot = screen.getByRole('status', { name: 'Service One: up (21ms)' });
    expect(healthyDot.className).toContain('bg-ok');
    expect(healthyDot.textContent).toBe('');
    expect(screen.getByRole('alert').textContent).toBe('Widget unavailable');

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: '',
        health: { c1: { status: 'healthy', status_code: 200, latency_ms: 9 } },
        widgets: { c1: { type: 'json_api', status: 'ok', rows: [{ label: 'QPS', value: '12' }] } },
      }),
    );
    const okCodeDot = screen.getByRole('status', { name: 'Service One: healthy 200 (9ms)' });
    expect(okCodeDot.className).toContain('bg-ok');

    rerender(<ServiceCard card={{ id: 'c2', name: 'Plain', href: 'https://plain.test', has_health: false }} />);
    const link = screen.getByRole('link', { name: 'Plain' });
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(link.getAttribute('data-variant')).toBe('stretched');
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('supports featured 3-column metric grid and semantic accentBar icon tone', () => {
    const card: StartpageCard = {
      id: 'feat-1',
      name: 'Featured Card',
      href: '/feat/',
      has_health: false,
      widget_type: 'json_api',
    };
    useConsoleStore.getState().setStartpageWidgets({
      fetched_at: 't1',
      health: {},
      widgets: {
        'feat-1': {
          type: 'json_api',
          status: 'ok',
          rows: [
            { label: 'CPU', value: '10%' },
            { label: 'Mem', value: '42%' },
            { label: 'Disk', value: '61%' },
          ],
        },
      },
    });

    const { container, rerender } = render(<ServiceCard card={card} accentBar="ok" />);
    const dlDefault = container.querySelector('dl');
    expect(dlDefault?.className).toContain('grid-cols-2');
    expect(dlDefault?.className).not.toContain('sm:grid-cols-3');
    expect(container.querySelector('[data-card-id="feat-1"] a span')?.className).toContain('text-ok');

    rerender(<ServiceCard card={card} featured={true} accentBar="info" />);
    const dlFeatured = container.querySelector('dl');
    expect(dlFeatured?.className).toContain('grid-cols-2');
    expect(dlFeatured?.className).toContain('sm:grid-cols-3');
    expect(container.querySelector('[data-card-id="feat-1"] a span')?.className).toContain('text-info');
  });

  it('renders compact tile layout with health dot, optional description, and isolates widget updates', () => {
    const card: StartpageCard = {
      id: 'tile-1',
      name: 'Quick App',
      href: 'https://quick.test',
      description: 'Fast single-line launcher description',
      has_health: true,
      widget_type: 'json_api',
    };
    useConsoleStore.getState().setStartpageWidgets({
      fetched_at: 't1',
      health: { 'tile-1': { status: 'ok', latency_ms: 15 } },
      widgets: { 'tile-1': { type: 'json_api', status: 'ok', rows: [{ label: 'Hidden', value: '99' }] } },
    });

    const commits = { count: 0 };
    const { container, rerender } = render(
      <Profiler id="tile" onRender={() => { commits.count += 1; }}>
        <ServiceCard card={card} layout="tile" accentBar="warn" />
      </Profiler>,
    );
    commits.count = 0;

    const root = container.querySelector('[data-card-id="tile-1"]');
    expect(root?.getAttribute('data-layout')).toBe('tile');
    expect(root?.getAttribute('data-variant')).toBe('default');
    expect(screen.queryByText('Hidden')).toBeNull();
    expect(screen.getByText('Fast single-line launcher description').className).toContain('truncate');
    const link = screen.getByRole('link', { name: /Quick App/ });
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(link.getAttribute('data-variant')).toBe('stretched');
    expect(within(link).queryByRole('status')).toBeNull();
    expect(link.querySelector('span')?.className).toContain('text-warn');
    const dot = screen.getByRole('status', { name: 'Quick App: ok (15ms)' });
    expect(dot.className).toContain('bg-ok');

    // Widget telemetry updates must not re-render tile cards.
    act(() => {
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: 't2',
        health: { 'tile-1': { status: 'ok', latency_ms: 15 } },
        widgets: { 'tile-1': { type: 'json_api', status: 'ok', rows: [{ label: 'Hidden', value: '100' }] } },
      });
    });
    expect(commits.count).toBe(0);

    // Tile without description or health omits both cleanly.
    rerender(
      <ServiceCard
        card={{ id: 'tile-2', name: 'Bare Tile', href: '/bare/', has_health: false }}
        layout="tile"
      />,
    );
    expect(screen.getByRole('link', { name: 'Bare Tile' }).getAttribute('target')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('hides description on glance_custom_api widget cards while preserving it on non-Glance cards', () => {
    const glanceCard: StartpageCard = {
      id: 'glance-desc',
      name: 'Glance Service',
      href: '/glance/',
      description: 'Hidden on glance card',
      has_health: false,
      widget_type: 'glance_custom_api',
    };
    const nativeCard: StartpageCard = {
      id: 'native-desc',
      name: 'Native Service',
      href: '/native/',
      description: 'Shown on native card',
      has_health: false,
      widget_type: 'json_api',
    };
    useConsoleStore.getState().setStartpageWidgets({
      fetched_at: 't1',
      health: {},
      widgets: {
        'glance-desc': { type: 'glance_custom_api', status: 'ok', html: '<div>Glance HTML</div>' },
        'native-desc': { type: 'json_api', status: 'ok', rows: [{ label: 'State', value: 'ok' }] },
      },
    });

    const { rerender } = render(<ServiceCard card={glanceCard} />);
    expect(screen.getByRole('link', { name: 'Glance Service' })).toBeTruthy();
    expect(screen.getByText('Glance HTML')).toBeTruthy();
    expect(screen.queryByText('Hidden on glance card')).toBeNull();

    rerender(<ServiceCard card={nativeCard} />);
    expect(screen.getByRole('link', { name: 'Native Service' })).toBeTruthy();
    expect(screen.getByText('Shown on native card')).toBeTruthy();
  });
});

// Advance each test past syncResource's 2s freshness window so earlier tests never suppress fetches.
let testClock = Date.UTC(2026, 11, 28);

describe('StartpageView', () => {
  beforeEach(() => {
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
    window.history.replaceState(null, '', '/');
    stubVisibility(false);
    testClock += 3_600_000;
    vi.useFakeTimers({ now: testClock, toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] });
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => undefined)));
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    stubVisibility(false);
  });

  it('shows Skeleton and Spinner while loading initial config', () => {
    render(<StartpageView />);
    expect(screen.getByText('Loading startpage')).toBeTruthy();
    expect(screen.getByText('Loading services')).toBeTruthy();
  });

  it('shows error Banner with Retry when initial config fails', async () => {
    const fetchMock = vi.fn((url: string) => {
      if (url === '/api/startpage') return Promise.resolve(new Response('{"error":"boom"}', { status: 503 }));
      return Promise.resolve(new Response(JSON.stringify(SAMPLE_WIDGETS), { status: 200 }));
    });
    vi.stubGlobal('fetch', fetchMock);
    render(<StartpageView />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByRole('alert').textContent).toContain('boom');

    fetchMock.mockImplementation((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url === '/api/startpage' ? SAMPLE_CONFIG : SAMPLE_WIDGETS), { status: 200 })),
    );
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByText('Homelab Hub')).toBeTruthy();
  });

  it('renders domain empty state when groups and bookmarks are both empty', () => {
    useConsoleStore.getState().setStartpageConfig({
      title: 'Empty Home',
      weather_enabled: false,
      groups: [],
      bookmarks: [],
    });
    render(<StartpageView />);
    expect(screen.getByText('No startpage services configured')).toBeTruthy();
  });

  it('renders weather strip (loading, metric, error), groups, cards, bookmarks, and stale banner', () => {
    useConsoleStore.getState().setStartpageConfig(SAMPLE_CONFIG);
    render(<StartpageView />);
    expect(screen.getByText('Loading weather')).toBeTruthy();

    act(() => useConsoleStore.getState().setStartpageWidgets(SAMPLE_WIDGETS));
    expect(screen.getByRole('group', { name: 'Current weather' })).toBeTruthy();
    expect(screen.getByLabelText('Current weather').textContent).toContain('62°F');
    expect(screen.getByLabelText('Current weather').textContent).toContain('Partly cloudy');
    expect(screen.getByLabelText('Current weather').textContent).toContain('Wind 9 mph');
    const consoleDot = screen.getByRole('status', { name: 'Aerial Console: up 200 (14ms)' });
    expect(consoleDot.className).toContain('bg-ok');
    const haDot = screen.getByRole('status', { name: 'Home Assistant: down 503 — unreachable (210ms)' });
    expect(haDot.className).toContain('bg-danger');
    expect(screen.getByText('24%')).toBeTruthy();
    expect(screen.getByText('78%')).toBeTruthy();
    expect(screen.getByText('95%')).toBeTruthy();
    expect(screen.getByText('Active')).toBeTruthy();
    expect(screen.getByText('Primary')).toBeTruthy();
    expect(screen.getByText('—')).toBeTruthy();
    expect(screen.getByText('auth failed')).toBeTruthy();
    expect(screen.getByText('Node A')).toBeTruthy();
    expect(screen.queryByText('No services in this group')).toBeNull();
    expect(screen.queryByText('No bookmarks')).toBeNull();
    const bookmarksRegion = screen.getByRole('region', { name: 'External links' });
    const statusLink = within(bookmarksRegion).getByRole('link', { name: /Status/ });
    expect(within(statusLink).getByText('ST')).toBeTruthy();
    expect(statusLink.getAttribute('target')).toBe('_blank');
    expect(statusLink.getAttribute('rel')).toBe('noopener noreferrer');

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        ...SAMPLE_WIDGETS,
        weather: { ...SAMPLE_WIDGETS.weather!, units: 'metric', temperature: 19, wind_speed: 12 },
      }),
    );
    expect(screen.getByLabelText('Current weather').textContent).toContain('19°C');
    expect(screen.getByLabelText('Current weather').textContent).toContain('12 km/h');

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        ...SAMPLE_WIDGETS,
        weather: { ...SAMPLE_WIDGETS.weather!, status: 'error', error: 'weather offline' },
      }),
    );
    expect(screen.getByText('weather offline')).toBeTruthy();

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        ...SAMPLE_WIDGETS,
        weather: { ...SAMPLE_WIDGETS.weather!, status: 'error' },
      }),
    );
    expect(screen.getByText('Weather unavailable')).toBeTruthy();

    act(() =>
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: 't-noweather',
        health: {},
        widgets: {},
      }),
    );
    expect(screen.queryByLabelText('Current weather')).toBeNull();

    act(() =>
      useConsoleStore.getState().setStartpageConfig({
        ...SAMPLE_CONFIG,
        bookmarks: [],
      }),
    );
    expect(screen.queryByRole('region', { name: 'External links' })).toBeNull();

    act(() => useConsoleStore.getState().failStartpageWidgets('refresh failed'));
    expect(screen.getByText('Showing last known startpage data')).toBeTruthy();
    expect(screen.getByText('refresh failed')).toBeTruthy();
  });

  it('pauses polling when tab is inactive or document is hidden', async () => {
    let widgetCalls = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url === '/api/startpage/widgets') widgetCalls += 1;
        return Promise.resolve(
          new Response(JSON.stringify(url === '/api/startpage' ? SAMPLE_CONFIG : SAMPLE_WIDGETS), { status: 200 }),
        );
      }),
    );

    const { rerender } = render(
      <TabActiveContext value={false}>
        <StartpageView />
      </TabActiveContext>,
    );
    await act(async () => {
      vi.advanceTimersByTime(60_000);
    });
    expect(widgetCalls).toBe(0);

    rerender(
      <TabActiveContext value={true}>
        <StartpageView />
      </TabActiveContext>,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const afterActive = widgetCalls;
    expect(afterActive).toBeGreaterThanOrEqual(1);

    stubVisibility(true);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      vi.advanceTimersByTime(60_000);
    });
    expect(widgetCalls).toBe(afterActive);
  });

  it('isolates per-card renders via React.Profiler when a single card updates', () => {
    const cardA: StartpageCard = { id: 'card-a', name: 'Card A', href: '/a/', has_health: true, widget_type: 'json_api' };
    const cardB: StartpageCard = { id: 'card-b', name: 'Card B', href: '/b/', has_health: true, widget_type: 'json_api' };
    useConsoleStore.getState().setStartpageWidgets({
      fetched_at: 't1',
      health: {
        'card-a': { status: 'up', latency_ms: 10 },
        'card-b': { status: 'up', latency_ms: 20 },
      },
      widgets: {
        'card-a': { type: 'json_api', status: 'ok', rows: [{ label: 'QPS', value: '5' }] },
        'card-b': { type: 'json_api', status: 'ok', rows: [{ label: 'QPS', value: '9' }] },
      },
    });

    const commits: Record<string, number> = { a: 0, b: 0 };
    render(
      <>
        <Profiler id="a" onRender={() => { commits['a'] = (commits['a'] ?? 0) + 1; }}>
          <ServiceCard card={cardA} />
        </Profiler>
        <Profiler id="b" onRender={() => { commits['b'] = (commits['b'] ?? 0) + 1; }}>
          <ServiceCard card={cardB} />
        </Profiler>
      </>,
    );
    commits['a'] = 0;
    commits['b'] = 0;

    act(() => {
      useConsoleStore.getState().setStartpageWidgets({
        fetched_at: 't2',
        health: {
          'card-a': { status: 'up', latency_ms: 99 },
          'card-b': { status: 'up', latency_ms: 20 },
        },
        widgets: {
          'card-a': { type: 'json_api', status: 'ok', rows: [{ label: 'QPS', value: '12' }] },
          'card-b': { type: 'json_api', status: 'ok', rows: [{ label: 'QPS', value: '9' }] },
        },
      });
    });

    expect(commits['a']).toBe(1);
    expect(commits['b']).toBe(0);
  });

  it('partitions widget cards into 12-column bento and non-widget cards into recessed dock sorted by group order', () => {
    const config: StartpageConfigResponse = {
      title: 'Bento Test',
      weather_enabled: false,
      groups: [
        {
          name: 'Secondary',
          order: 2,
          columns: 3,
          items: [
            { id: 'tile-b', name: 'Tile B', href: '/tile-b/', has_health: false },
            {
              id: 'widget-compact',
              name: 'Compact Widget',
              href: '/compact/',
              has_health: false,
              widget_type: 'json_api',
            },
          ],
        },
        {
          name: 'Primary',
          order: 1,
          columns: 3,
          items: [
            { id: 'tile-a', name: 'Tile A', href: '/tile-a/', description: 'First launcher', has_health: true },
            {
              id: 'widget-ha',
              name: 'Home Assistant',
              href: 'https://ha.example.test',
              has_health: true,
              widget_type: 'homeassistant',
            },
            {
              id: 'widget-dense',
              name: 'Dense Metrics',
              href: '/dense/',
              has_health: false,
              widget_type: 'json_api',
            },
          ],
        },
      ],
      bookmarks: [
        {
          name: 'Ops',
          order: 2,
          items: [{ name: 'Logs', href: '/logs/', description: 'Central logs' }],
        },
        {
          name: 'Ref',
          order: 1,
          items: [{ name: 'Docs', href: 'https://docs.example.test', icon: 'docs' }],
        },
      ],
    };

    useConsoleStore.getState().setStartpageConfig(config);
    useConsoleStore.getState().setStartpageWidgets({
      fetched_at: 't1',
      health: {
        'tile-a': { status: 'up', latency_ms: 8 },
        'widget-ha': { status: 'up', latency_ms: 15 },
      },
      widgets: {
        'widget-dense': {
          type: 'json_api',
          status: 'ok',
          rows: [
            { label: 'R1', value: '1' },
            { label: 'R2', value: '2' },
            { label: 'R3', value: '3' },
            { label: 'R4', value: '4' },
          ],
        },
        'widget-compact': {
          type: 'json_api',
          status: 'ok',
          rows: [{ label: 'R1', value: '1' }],
        },
      },
    });

    render(<StartpageView showHeader={false} />);

    // Unified main section: bento widgets above compact tiles without a visible section heading.
    expect(screen.queryByRole('region', { name: 'Live telemetry' })).toBeNull();
    const servicesSection = screen.getByRole('region', { name: 'Services' });
    expect(within(servicesSection).queryByRole('heading')).toBeNull();

    const bentoSlots = Array.from(servicesSection.querySelectorAll('[data-bento-span]'));
    expect(bentoSlots).toHaveLength(3);
    const liveCards = bentoSlots
      .map((slot) => slot.querySelector('[data-card-id]')?.getAttribute('data-card-id'));
    expect(liveCards).toEqual(['widget-ha', 'widget-dense', 'widget-compact']);

    const haSlot = servicesSection.querySelector('[data-card-id="widget-ha"]')?.parentElement;
    const denseSlot = servicesSection.querySelector('[data-card-id="widget-dense"]')?.parentElement;
    const compactSlot = servicesSection.querySelector('[data-card-id="widget-compact"]')?.parentElement;
    expect(haSlot?.getAttribute('data-bento-span')).toBe('wide');
    expect(haSlot?.className).toContain('lg:col-span-6');
    expect(denseSlot?.getAttribute('data-bento-span')).toBe('wide');
    expect(denseSlot?.className).toContain('lg:col-span-6');
    expect(denseSlot?.querySelector('dl')?.className).toContain('sm:grid-cols-3');
    expect(compactSlot?.getAttribute('data-bento-span')).toBe('compact');
    expect(compactSlot?.className).toContain('lg:col-span-3');
    expect(compactSlot?.querySelector('dl')?.className).not.toContain('sm:grid-cols-3');

    // Compact tiles sorted by group.order inside the same Services section.
    const dockCards = Array.from(servicesSection.querySelectorAll('[data-layout="tile"]'));
    expect(dockCards.map((el) => el.getAttribute('data-card-id'))).toEqual(['tile-a', 'tile-b']);

    // External links ribbon: ordered by group.order with external rel protection and no skipped heading level.
    const bookmarksSection = screen.getByRole('region', { name: 'External links' });
    expect(within(bookmarksSection).getByRole('heading', { level: 2, name: 'External links' })).toBeTruthy();
    const bookmarkLinks = within(bookmarksSection).getAllByRole('link');
    expect(bookmarkLinks.map((a) => a.textContent)).toEqual(['Docs', 'Logs']);
    expect(bookmarkLinks[0]?.getAttribute('rel')).toBe('noopener noreferrer');
    expect(bookmarkLinks[1]?.getAttribute('rel')).toBeNull();
  });

  it('filters across group names, descriptions, hrefs, ids, and bookmark metadata and shows empty-search fallback', () => {
    useConsoleStore.getState().setStartpageConfig(SAMPLE_CONFIG);
    useConsoleStore.getState().setStartpageWidgets(SAMPLE_WIDGETS);

    const { rerender } = render(<StartpageView showHeader={false} searchQuery="plain" />);
    expect(screen.getByRole('region', { name: 'External links' })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Plain Link/ })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Services' })).toBeNull();

    // Matches card by description.
    rerender(<StartpageView showHeader={false} searchQuery="smart home" />);
    expect(screen.getByText('Home Assistant')).toBeTruthy();
    expect(screen.queryByText('Aerial Console')).toBeNull();

    // Matches bookmark by group name.
    rerender(<StartpageView showHeader={false} searchQuery="docs" />);
    expect(screen.getByRole('link', { name: /Architecture/ })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Status/ })).toBeTruthy();

    // Matches nothing -> shows domain empty-search fallback.
    rerender(<StartpageView showHeader={false} searchQuery="zzznomatch" />);
    expect(screen.getByText('No matches for "zzznomatch"')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Services' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'External links' })).toBeNull();
  });

  it('uses lg:grid-cols-3 for 9 non-widget tiles and lg:grid-cols-4 for 8 non-widget tiles', () => {
    const makeTiles = (count: number): StartpageConfigResponse => ({
      title: 'Homelab',
      weather_enabled: false,
      groups: [
        {
          name: 'Services',
          order: 1,
          columns: 4,
          items: Array.from({ length: count }, (_, idx) => ({
            id: `svc-${idx + 1}`,
            name: `Service ${idx + 1}`,
            href: `https://svc-${idx + 1}.example.test`,
            has_health: false,
          })),
        },
      ],
      bookmarks: [],
    });

    useConsoleStore.getState().setStartpageConfig(makeTiles(9));
    useConsoleStore.getState().setStartpageWidgets({ fetched_at: 't1', health: {}, widgets: {} });
    const { rerender } = render(<StartpageView showHeader={false} />);

    const nineSection = screen.getByRole('region', { name: 'Services' });
    const nineGrid = nineSection.querySelector('.grid');
    expect(nineGrid?.className).toContain('lg:grid-cols-3');
    expect(nineGrid?.className).not.toContain('lg:grid-cols-4');

    useConsoleStore.getState().setStartpageConfig(makeTiles(8));
    rerender(<StartpageView showHeader={false} />);

    const eightSection = screen.getByRole('region', { name: 'Services' });
    const eightGrid = eightSection.querySelector('.grid');
    expect(eightGrid?.className).toContain('lg:grid-cols-4');
    expect(eightGrid?.className).not.toContain('lg:grid-cols-3');
  });
});
