import { act, cleanup, render, screen } from '@testing-library/react';
import { Profiler, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BuildsAPIResponse, ClusterResponse, FactsAPIResponse, SchedulesAPIResponse } from '../api/types';
import { useConsoleStore } from '../store/store';
import { Header, RAIL_COLLAPSED_STORAGE_KEY, readRailCollapsed, writeRailCollapsed } from './Header';

// Every Icon render is recorded as "name:size", which pins down exactly which components
// re-rendered: tab buttons render 14px icons (ThemeToggle and BrandMark use inline SVGs).
const iconRenders = vi.hoisted((): string[] => []);
vi.mock('@aerial/ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@aerial/ui')>();
  return {
    ...actual,
    Icon: ({ name, size = 16 }: { name: string; size?: number }) => {
      iconRenders.push(`${name}:${size}`);
      return <svg data-icon={name} />;
    },
  };
});

const CLUSTER = {
  system_time: '2026-11-08T12:00:00Z',
  active_tasks: [{ id: 't1' }, { id: 't2' }],
  services: [
    { name: 'eri', status: 'healthy' },
    { name: 'haro', status: 'healthy' },
    { name: 'coven', status: 'healthy' },
    { name: 'vision', status: 'down' },
  ],
} as unknown as ClusterResponse;

const SCHEDULES = { summary: { total_active: 40 }, crons: [], one_shots: [] } as unknown as SchedulesAPIResponse;
const FACTS: FactsAPIResponse = { facts: [], total: 150, limit: 0, offset: 0 };
const BUILDS = { running_count: 2, queued_count: 3, builds: [] } as unknown as BuildsAPIResponse;

function badges(): Record<string, string | null> {
  const out: Record<string, string | null> = {};
  for (const tab of screen.getAllByRole('tab')) {
    const label = tab.querySelector('span')?.textContent ?? '';
    out[label] = tab.querySelector('[data-tone]')?.textContent ?? null;
  }
  return out;
}

describe('Header', () => {
  beforeEach(() => {
    vi.stubGlobal('matchMedia', undefined);
    window.localStorage.clear();
    document.cookie = 'theme=; path=/; max-age=0';
    delete document.documentElement.dataset.theme;
    document.documentElement.style.colorScheme = '';
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
    window.history.replaceState(null, '', '/console/next/');
    iconRenders.length = 0;
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    cleanup();
  });

  it('matches the static header before any data arrives', () => {
    render(<Header />);
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview');
    expect(screen.getByText('Aerial Console')).toBeTruthy();
    expect(screen.getByText('Ready')).toBeTruthy();
    expect(badges()).toEqual({ Overview: null, Tasks: '0', Schedules: '0', Memory: '0', Builds: '0', Docket: null });
    const telemetry = screen.getByRole('tab', { name: /Overview/ });
    expect(telemetry.getAttribute('aria-selected')).toBe('true');
    const rail = document.getElementById('command-rail');
    expect(rail?.getAttribute('data-collapsed')).toBe('false');
    expect(rail?.querySelectorAll('[role="separator"]')).toHaveLength(2);
    expect(document.querySelectorAll('#permet-score-val')).toHaveLength(1);
    const gauge = document.getElementById('permet-score-val')?.closest('[role="status"]');
    expect(gauge?.getAttribute('aria-live')).toBe('polite');
    expect(document.getElementById('command-rail-toggle')?.getAttribute('data-touch-target')).toBe('true');
  });

  it('toggles the command rail and persists state to localStorage', () => {
    const { unmount } = render(<Header />);
    const rail = document.getElementById('command-rail');
    const collapseBtn = screen.getByRole('button', { name: 'Collapse navigation rail' });
    expect(collapseBtn.getAttribute('aria-expanded')).toBe('true');

    act(() => collapseBtn.click());
    expect(rail?.getAttribute('data-collapsed')).toBe('true');
    expect(window.localStorage.getItem(RAIL_COLLAPSED_STORAGE_KEY)).toBe('true');
    const expandBtn = screen.getByRole('button', { name: 'Expand navigation rail' });
    expect(expandBtn.getAttribute('aria-expanded')).toBe('false');
    expect(document.getElementById('permet-score-val')?.classList.contains('sr-only')).toBe(true);
    unmount();

    // Persisted collapsed state hydrates on next mount.
    render(<Header />);
    expect(document.getElementById('command-rail')?.getAttribute('data-collapsed')).toBe('true');

    act(() => screen.getByRole('button', { name: 'Expand navigation rail' }).click());
    expect(window.localStorage.getItem(RAIL_COLLAPSED_STORAGE_KEY)).toBe('false');
    expect(document.getElementById('command-rail')?.getAttribute('data-collapsed')).toBe('false');
  });

  it('handles restricted localStorage gracefully for rail persistence', () => {
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    const setSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    expect(readRailCollapsed()).toBe(false);
    expect(() => writeRailCollapsed(true)).not.toThrow();
    getSpy.mockRestore();
    setSpy.mockRestore();
  });

  it('renders mobile utility header without command rail and responds to matchMedia changes without remounting children', () => {
    let matches = false;
    const listeners = new Set<() => void>();
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query === '(min-width: 48rem)' ? matches : false,
      media: query,
      addEventListener: (_event: string, cb: () => void) => listeners.add(cb),
      removeEventListener: (_event: string, cb: () => void) => listeners.delete(cb),
    }));

    let mounts = 0;
    function StatefulChild() {
      const [count, setCount] = useState(() => {
        mounts += 1;
        return 0;
      });
      return (
        <button type="button" onClick={() => setCount((c) => c + 1)}>
          Count: {count}
        </button>
      );
    }

    render(
      <Header>
        <StatefulChild />
      </Header>,
    );
    expect(document.getElementById('command-rail')).toBeNull();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Aerial Console');
    expect(screen.getByText('Ready')).toBeTruthy();
    expect(document.querySelectorAll('#permet-score-val')).toHaveLength(1);
    expect(document.getElementById('permet-score-val')?.closest('[role="status"]')?.getAttribute('aria-live')).toBe('polite');
    expect(screen.getByRole('button', { name: 'All' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Aerial' }).getAttribute('data-touch-target')).toBe('true');

    act(() => screen.getByRole('button', { name: 'Count: 0' }).click());
    expect(screen.getByRole('button', { name: 'Count: 1' })).toBeTruthy();
    expect(mounts).toBe(1);

    act(() => {
      matches = true;
      for (const cb of listeners) cb();
    });
    expect(document.getElementById('command-rail')).not.toBeNull();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Overview');
    expect(document.querySelectorAll('#permet-score-val')).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Count: 1' })).toBeTruthy();
    expect(mounts).toBe(1);

    act(() => {
      matches = false;
      for (const cb of listeners) cb();
    });
    expect(document.getElementById('command-rail')).toBeNull();
    expect(screen.getByRole('button', { name: 'Count: 1' })).toBeTruthy();
    expect(mounts).toBe(1);
  });

  it('renders badge counts and permet score from the store', () => {
    render(<Header />);
    act(() => {
      const s = useConsoleStore.getState();
      s.setCluster(CLUSTER);
      s.setSchedules(SCHEDULES);
      s.setFacts(FACTS);
      s.setBuilds(BUILDS);
    });
    expect(badges()).toEqual({ Overview: null, Tasks: '2', Schedules: '40', Memory: '150', Builds: '5', Docket: null });
    const score = screen.getByText('3 / 4 Healthy');
    expect(score.closest('[data-tone]')?.getAttribute('data-tone')).toBe('warn');
  });

  it('clicking a tab navigates through the store', () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    render(<Header />);
    act(() => screen.getByRole('tab', { name: /Builds/ }).click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('builds');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Builds');
    expect(screen.getByRole('tab', { name: /Builds/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('tab', { name: /Overview/ }).getAttribute('aria-selected')).toBe('false');
    expect(scrollTo).not.toHaveBeenCalled();

    Object.defineProperty(window, 'scrollY', { value: 240, configurable: true });
    act(() => screen.getByRole('tab', { name: /Builds/ }).click());
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, left: 0, behavior: 'instant' });
    Object.defineProperty(window, 'scrollY', { value: 0, configurable: true });
  });

  it('mounts the ThemeToggle in the header and toggles the root theme', () => {
    render(<Header />);
    const toggle = screen.getByRole('button', { name: 'Switch to light theme' });
    expect(toggle.getAttribute('data-icon-only')).toBe('true');
    act(() => toggle.click());
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('renders agent selector pills and updates selectedAgent on click', () => {
    render(<Header />);
    const all = screen.getByRole('button', { name: 'All' });
    const aerial = screen.getByRole('button', { name: 'Aerial' });

    expect(all.getAttribute('aria-pressed')).toBe('true');
    expect(aerial.getAttribute('aria-pressed')).toBe('false');

    act(() => aerial.click());
    expect(useConsoleStore.getState().selectedAgent).toBe('aerial');
    expect(aerial.getAttribute('aria-pressed')).toBe('true');
    expect(all.getAttribute('aria-pressed')).toBe('false');

    // Re-clicking the active agent toggle keeps it selected.
    act(() => aerial.click());
    expect(useConsoleStore.getState().selectedAgent).toBe('aerial');
    expect(aerial.getAttribute('aria-pressed')).toBe('true');
  });

  it('renders configured_agents from cluster status payload', () => {
    render(<Header />);
    act(() => {
      useConsoleStore.getState().setCluster({
        ...CLUSTER,
        configured_agents: ['aerial', 'agent-alpha'],
      });
    });
    expect(screen.getByRole('button', { name: 'All' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Aerial' })).toBeTruthy();
    const alpha = screen.getByRole('button', { name: 'Agent-alpha' });
    expect(alpha).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Agent-beta' })).toBeNull();

    act(() => alpha.click());
    expect(useConsoleStore.getState().selectedAgent).toBe('agent-alpha');
    expect(alpha.getAttribute('aria-pressed')).toBe('true');
  });
});

interface IsolationRow {
  name: string;
  update: () => void;
  /** Icon renders caused by the update: which tab buttons (or the brand) re-rendered. */
  wantIcons: string[];
  /** Commits of the header subtree. */
  wantCommits: number;
}

const isolationRows: IsolationRow[] = [
  {
    name: 'ui slice: only the two affected tab buttons re-render, never the header shell',
    update: () => useConsoleStore.getState().setActiveTab('memory'),
    wantIcons: ['bolt:14', 'brain:14'],
    // Commit 1 switches the tab and title; commit 2 measures the active tab for Base UI Tabs.Indicator.
    wantCommits: 2,
  },
  {
    name: 'drawer slice: nothing in the header renders',
    update: () => useConsoleStore.getState().openDrawer({ kind: 'service', name: 'eri' }),
    wantIcons: [],
    wantCommits: 0,
  },
  {
    name: 'identical status poll: nothing renders',
    update: () => useConsoleStore.getState().setCluster(structuredClone(CLUSTER)),
    wantIcons: [],
    wantCommits: 0,
  },
  {
    name: 'schedule run poll: nothing renders',
    update: () => useConsoleStore.getState().setScheduleRuns({ status: 'ok', total: 0, limit: 50, offset: 0, runs: [] }),
    wantIcons: [],
    wantCommits: 0,
  },
  {
    name: 'facts poll: only the memory badge button re-renders',
    update: () => useConsoleStore.getState().setFacts({ ...FACTS, total: 151 }),
    wantIcons: ['brain:14'],
    wantCommits: 1,
  },
  {
    name: 'selectedAgent change: agent selector and affected tab badges re-render',
    update: () => useConsoleStore.getState().setSelectedAgent('agent-alpha'),
    wantIcons: ['brain:14', 'target:14'],
    wantCommits: 1,
  },
];

describe('Header render isolation', () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.cookie = 'theme=; path=/; max-age=0';
    delete document.documentElement.dataset.theme;
    document.documentElement.style.colorScheme = '';
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
    useConsoleStore.getState().setCluster(CLUSTER);
    useConsoleStore.getState().setFacts(FACTS);
  });
  afterEach(cleanup);

  it.each(isolationRows)('$name', ({ update, wantIcons, wantCommits }) => {
    let commits = 0;
    render(
      <Profiler id="header" onRender={() => commits++}>
        <Header />
      </Profiler>,
    );
    iconRenders.length = 0;
    commits = 0;

    act(update);

    expect(iconRenders.sort()).toEqual(wantIcons);
    expect(commits).toBe(wantCommits);
  });
});
