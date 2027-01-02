import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Profiler, type ProfilerOnRenderCallback } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TabActiveContext } from '../../hooks/useTabActive';
import type { FactItem, FactsAPIResponse } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import MemoryView from './MemoryView';
import { Shortcuts, text } from '../../test/dom';
import { type FetchMock, json, stubFetch } from '../../test/fetch';
import { fact } from '../../test/fixtures';

const NOW = Date.parse('2026-11-08T12:00:00Z');

// Importance order: 12, 7, 9, 30, 4.
const FACTS: readonly FactItem[] = [
  fact(4, 'Prefers mechanical keyboards', 1),
  fact(9, 'Prefers oat milk in lattes', 3, '2026-11-08T09:00:00Z'),
  fact(12, 'Builds ship through Vanadis', 5, '2026-11-08T11:59:30Z'),
  fact(30, 'Oat milk is the default', 1),
  fact(7, 'Uses dark mode everywhere', 3, '2026-11-08T11:00:00Z'),
];
const payload = (facts: readonly FactItem[] = FACTS): FactsAPIResponse => ({
  facts: facts.map((f) => ({ ...f })),
  total: facts.length,
  limit: 500,
  offset: 0,
  status: 'ok',
});

let fetchMock: FetchMock;
const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  fetchMock = stubFetch();
  writeText.mockReset();
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  vi.useFakeTimers({ now: NOW, toFake: ['Date'] });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const seed = (data: FactsAPIResponse): void => act(() => useConsoleStore.getState().setFacts(data));
const nodes = (): string[] => [...document.querySelectorAll('.fact-category-tag')].map((el) => el.textContent ?? '');
const search = (): HTMLInputElement => screen.getByRole('searchbox', { name: 'Search memory facts' });

describe('MemoryView lifecycle', () => {
  it.each([
    { name: 'loading', data: null, error: null, wantSkeletons: 6, wantAlert: '', wantStatus: 'OPTIMAL', wantTotal: '--', wantPills: 1 },
    { name: 'error', data: null, error: 'Brain offline', wantSkeletons: 0, wantAlert: 'Brain offline', wantStatus: 'DEGRADED', wantTotal: '--', wantPills: 1 },
    { name: 'error over cached facts', data: payload(), error: 'Brain offline', wantSkeletons: 0, wantAlert: 'Brain offline', wantStatus: 'DEGRADED', wantTotal: '5', wantPills: 3 },
    { name: 'ready', data: payload(), error: null, wantSkeletons: 0, wantAlert: '', wantStatus: 'OPTIMAL', wantTotal: '5', wantPills: 3 },
  ])('$name', ({ data, error, wantSkeletons, wantAlert, wantStatus, wantTotal, wantPills }) => {
    act(() => {
      if (data !== null) useConsoleStore.getState().setFacts(data);
      if (error !== null) useConsoleStore.getState().failFacts(error);
    });
    render(<MemoryView />);
    expect(document.querySelectorAll('[data-slot="fact-skeleton"]')).toHaveLength(wantSkeletons);
    expect(text('[role="alert"] p')).toBe(wantAlert);
    expect(text('#memory-store-status')).toBe(wantStatus);
    expect(text('#memory-total-count')).toBe(wantTotal);
    expect(document.querySelectorAll('[aria-label="Category Filters"] button[data-variant="segmented"]')).toHaveLength(wantPills);
  });

  it('shows metrics, the sync time and cards in importance order', () => {
    seed(payload());
    render(<MemoryView />);
    expect(screen.getByText('3 REINFORCED')).toBeTruthy();
    expect(screen.getByText('SENSES')).toBeTruthy();
    expect(text('#memory-avg-importance')).toBe('2.60x');
    expect(screen.getByText(`SYNCED ${new Date(NOW).toLocaleTimeString()}`)).toBeTruthy();
    expect(nodes()).toEqual(['NODE #12', 'NODE #7', 'NODE #9', 'NODE #30', 'NODE #4']);
    expect(text('.fact-card')).toBe('NODE #12aerial 5xBuilds ship through Vanadis 30s AGOCOPY');
    expect(document.querySelectorAll('.fact-card.high-importance')).toHaveLength(3);
    expect(text('#memory-results-count')).toBe('SHOWING 5 / 5 NODES');
  });
});

describe('MemoryView filters', () => {
  it.each([
    { name: 'reinforced pill', pill: 'REINFORCED', query: '', want: ['NODE #12', 'NODE #7', 'NODE #9'], results: 'SHOWING 3 / 5 NODES', marks: [] },
    { name: 'base pill', pill: 'BASE', query: '', want: ['NODE #30', 'NODE #4'], results: 'SHOWING 2 / 5 NODES', marks: [] },
    { name: 'search highlights case-insensitively', pill: 'ALL', query: ' oat MILK ', want: ['NODE #9', 'NODE #30'], results: 'SHOWING 2 / 5 NODES', marks: ['oat milk', 'Oat milk'] },
    { name: 'search by node id', pill: 'ALL', query: '30', want: ['NODE #30'], results: 'SHOWING 1 / 5 NODES', marks: [] },
    { name: 'pill and search combine', pill: 'REINFORCED', query: 'oat', want: ['NODE #9'], results: 'SHOWING 1 / 5 NODES', marks: ['oat'] },
    { name: 'no matches', pill: 'BASE', query: 'vanadis', want: [], results: 'SHOWING 0 / 5 NODES', marks: [] },
  ])('$name', ({ pill, query, want, results, marks }) => {
    seed(payload());
    render(<MemoryView />);
    fireEvent.click(screen.getByRole('button', { name: new RegExp(`^${pill} `) }));
    fireEvent.change(search(), { target: { value: query } });
    expect(nodes()).toEqual(want);
    expect(text('#memory-results-count')).toBe(results);
    expect([...document.querySelectorAll('mark')].map((m) => m.textContent)).toEqual(marks);
    expect(screen.getByRole('button', { name: new RegExp(`^${pill} `) }).getAttribute('aria-pressed')).toBe('true');
    expect(document.querySelectorAll('[data-empty-state="true"]')).toHaveLength(want.length === 0 ? 1 : 0);
  });

  it.each([
    { name: 'clear button', how: 'button' },
    { name: 'Escape in the search box', how: 'escape' },
  ])('clears the search with the $name', ({ how }) => {
    seed(payload());
    render(
      <>
        <Shortcuts tab="memory" />
        <MemoryView />
      </>,
    );
    fireEvent.change(search(), { target: { value: 'keyboards' } });
    expect(nodes()).toEqual(['NODE #4']);
    if (how === 'button') {
      fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    } else {
      search().focus();
      fireEvent.keyDown(window, { key: 'Escape' });
    }
    expect(search().value).toBe('');
    expect(nodes()).toHaveLength(5);
  });
});

describe('MemoryView rendering cost', () => {
  it('an identical payload re-renders nothing', () => {
    seed(payload());
    const renders: string[] = [];
    const onRender: ProfilerOnRenderCallback = (id) => renders.push(id);
    render(
      <Profiler id="memory" onRender={onRender}>
        <MemoryView />
      </Profiler>,
    );
    renders.length = 0;
    seed(payload());
    expect(renders).toEqual([]);
    seed(payload([...FACTS, fact(50, 'A new fact', 1)]));
    expect(renders.length).toBeGreaterThan(0);
    expect(nodes()).toHaveLength(6);
  });
});

describe('MemoryView actions', () => {
  it('copies a fact', async () => {
    seed(payload());
    render(<MemoryView />);
    await act(async () => {
      fireEvent.click(screen.getAllByRole('button', { name: 'Copy fact text' })[0] as HTMLElement);
      await Promise.resolve();
    });
    expect(writeText.mock.calls).toEqual([['Builds ship through Vanadis']]);
  });

  it.each([
    { name: 'sync button refetches and re-stamps', button: 'Sync', error: null },
    { name: 'retry after a failure', button: 'Retry', error: 'Brain offline' },
  ])('$name', async ({ button, error }) => {
    seed(payload());
    if (error !== null) act(() => useConsoleStore.getState().failFacts(error));
    render(<MemoryView />);
    fetchMock.mockImplementation(() => json(200, payload()));
    vi.setSystemTime(NOW + 60_000);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: new RegExp(button) }));
      await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    });
    await act(async () => {
      await vi.waitFor(() => expect(screen.getByText(`SYNCED ${new Date(NOW + 60_000).toLocaleTimeString()}`)).toBeTruthy());
    });
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/facts');
    expect(useConsoleStore.getState().memory.facts.error).toBeNull();
  });

  it('a failed sync keeps the previous stamp', async () => {
    seed(payload());
    render(<MemoryView />);
    fetchMock.mockImplementation(() => json(502, { error: 'nope' }));
    vi.setSystemTime(NOW + 60_000);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Sync/ }));
      await vi.waitFor(() => expect(useConsoleStore.getState().memory.facts.error).not.toBeNull());
    });
    expect(screen.getByText(`SYNCED ${new Date(NOW).toLocaleTimeString()}`)).toBeTruthy();
  });

  it.each([
    { name: 'retries a failed boot load on open', data: null, error: 'Brain offline', tabs: [true], wantFetches: 1 },
    { name: 'does not refetch loaded facts on open', data: payload(), error: null, tabs: [true], wantFetches: 0 },
    { name: 'loads full facts on first open when cache is empty', data: null, error: null, tabs: [true], wantFetches: 1 },
    { name: 'waits while its tab is hidden', data: null, error: 'Brain offline', tabs: [false], wantFetches: 0 },
    { name: 'retries once its hidden tab is shown', data: null, error: 'Brain offline', tabs: [false, true], wantFetches: 1 },
    { name: 'loads full facts once its hidden tab is shown', data: null, error: null, tabs: [false, true], wantFetches: 1 },
  ])('$name', ({ data, error, tabs, wantFetches }) => {
    act(() => {
      if (data !== null) useConsoleStore.getState().setFacts(data);
      if (error !== null) useConsoleStore.getState().failFacts(error);
    });
    const inTab = (active: boolean | undefined) => (
      <TabActiveContext value={active ?? true}>
        <MemoryView />
      </TabActiveContext>
    );
    const { rerender } = render(inTab(tabs[0]));
    for (const active of tabs.slice(1)) rerender(inTab(active));
    expect(fetchMock).toHaveBeenCalledTimes(wantFetches);
  });

  it('switches between Facts and Entity Graph sub-views', async () => {
    seed(payload());
    fetchMock.mockImplementation(() => json(200, { entities: [], edges: [], status: 'ok' }));
    render(<MemoryView />);

    const graphBtn = screen.getByRole('button', { name: 'Entity Graph' });
    const factsBtn = screen.getByRole('button', { name: 'Facts' });
    expect(factsBtn.getAttribute('aria-pressed')).toBe('true');
    expect(graphBtn.getAttribute('aria-pressed')).toBe('false');

    await act(async () => {
      fireEvent.click(graphBtn);
    });
    expect(graphBtn.getAttribute('aria-pressed')).toBe('true');
    // Re-clicking the active sub-view toggle keeps Entity Graph selected.
    await act(async () => {
      fireEvent.click(graphBtn);
    });
    expect(graphBtn.getAttribute('aria-pressed')).toBe('true');
    expect(await screen.findByRole('searchbox', { name: 'Search entity graph' })).toBeTruthy();

    fireEvent.click(factsBtn);
    expect(factsBtn.getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('searchbox', { name: 'Search memory facts' })).toBeTruthy();
  });

  it('exposes metrics landmark, loading status region, and touch-targeted filter toggles', () => {
    render(<MemoryView />);
    expect(screen.getByRole('region', { name: 'Memory metrics' })).toBeTruthy();
    expect(screen.getByRole('status', { name: 'Loading memory facts' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Memory view mode' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('group', { name: 'Category Filters' }).getAttribute('data-touch-target')).toBe('true');
  });
});
