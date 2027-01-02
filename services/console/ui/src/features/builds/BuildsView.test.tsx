import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ProfilerOnRenderCallback } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BuildDetailAPIResponse, BuildsAPIResponse, VanadisBuildDTO, VanadisChunkDTO } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { BuildDagGraph, BuildDetailPanel } from './BuildDetail';
import BuildsView from './BuildsView';
import { Shortcuts, text } from '../../test/dom';
import { type FetchMock, json, pending, stubFetch } from '../../test/fetch';
import { at, build, chunk } from '../../test/fixtures';

const NOW = Date.parse(at(12, 0));

// b-run started 11:10 (running 50m); b-done ran 9:10-9:28 the same day; b-q has not started.
const RUN = build('b-run', 'running', 'Kiosk refresh', [
  chunk('r1', 0, 'merged', { started_at: at(11, 10), completed_at: at(11, 20), pr_number: 41, repo: 'acme/kiosk' }),
  chunk('r2', 1, 'in_progress', { started_at: at(11, 20) }),
]);
const QUEUED = build('b-q', 'queued', 'Synapse hooks', [chunk('q1', 0, 'pending')]);
const DONE = build('b-done', 'completed', 'Docs pass', [
  chunk('d1', 0, 'merged', { started_at: at(9, 10), completed_at: at(9, 28) }),
]);
const FAILED = build('b-fail', 'failed', 'Kiosk widgets', [chunk('f1', 0, 'failed', { started_at: at(8, 0), completed_at: at(8, 5) })]);
const BUILDS = [RUN, QUEUED, DONE, FAILED];

const payload = (builds: readonly VanadisBuildDTO[] = BUILDS, extra: Partial<BuildsAPIResponse> = {}): BuildsAPIResponse => ({
  status: 'ok',
  total: builds.length,
  running_count: 1,
  queued_count: 1,
  completed_count: 2,
  builds: structuredClone(builds),
  ...extra,
});

let fetchMock: FetchMock;

beforeEach(() => {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  fetchMock = stubFetch();
  vi.useFakeTimers({ now: NOW, toFake: ['Date', 'setInterval', 'clearInterval'] });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const seed = (data: BuildsAPIResponse): void => act(() => useConsoleStore.getState().setBuilds(data));
const titles = (): string[] => [...document.querySelectorAll('.build-title')].map((el) => el.textContent ?? '');
const card = (id: string): HTMLElement => document.querySelector(`[data-build-id="${id}"]`) as HTMLElement;
const pill = (label: string): HTMLElement =>
  within(screen.getByRole('group', { name: 'Build Queue Filter Pills' })).getByRole('button', { name: new RegExp(`^${label} `) });
const search = (): HTMLInputElement => screen.getByRole('searchbox', { name: 'Search builds' });

describe('BuildsView lifecycle', () => {
  it.each([
    { name: 'loading', data: null, error: null, wantSkeletons: 4, wantCards: 0, wantErrorCard: false, wantBanner: false, wantResults: 'SHOWING 0 / 0 BUILDS', wantProgress: '0/0' },
    { name: 'ready', data: payload(), error: null, wantSkeletons: 0, wantCards: 4, wantErrorCard: false, wantBanner: false, wantResults: 'SHOWING 4 / 4 BUILDS', wantProgress: '2/5' },
    { name: 'empty queue', data: payload([]), error: null, wantSkeletons: 0, wantCards: 0, wantErrorCard: false, wantBanner: false, wantResults: 'SHOWING 0 / 0 BUILDS', wantProgress: '0/0' },
    { name: 'failed first poll shows the error, not a skeleton', data: null, error: 'HTTP 502', wantSkeletons: 0, wantCards: 0, wantErrorCard: true, wantBanner: true, wantResults: 'SHOWING 0 / 0 BUILDS', wantProgress: '0/0' },
    { name: 'stale list under a failed poll', data: payload(), error: 'HTTP 502', wantSkeletons: 0, wantCards: 4, wantErrorCard: false, wantBanner: true, wantResults: 'SHOWING 4 / 4 BUILDS', wantProgress: '2/5' },
    { name: 'degraded payload with builds stays data', data: payload(BUILDS, { status: 'degraded' }), error: null, wantSkeletons: 0, wantCards: 4, wantErrorCard: false, wantBanner: true, wantResults: 'SHOWING 4 / 4 BUILDS', wantProgress: '2/5' },
    { name: 'empty error payload is an error, not an idle queue', data: payload([], { status: 'error', error: 'Upstream vanadis error occurred' }), error: null, wantSkeletons: 0, wantCards: 0, wantErrorCard: true, wantBanner: true, wantResults: 'SHOWING 0 / 0 BUILDS', wantProgress: '0/0' },
  ])('$name', ({ data, error, wantSkeletons, wantCards, wantErrorCard, wantBanner, wantResults, wantProgress }) => {
    act(() => {
      if (data !== null) useConsoleStore.getState().setBuilds(data);
      if (error !== null) useConsoleStore.getState().failBuilds(error);
    });
    render(<BuildsView />);
    expect(document.querySelectorAll('[data-slot="build-skeleton"]')).toHaveLength(wantSkeletons);
    expect(document.querySelectorAll('.build-card')).toHaveLength(wantCards);
    expect(screen.queryByText('Reconnecting — showing cached data') !== null).toBe(wantBanner);
    expect(text('#builds-results-count')).toBe(wantResults);
    expect(text('#builds-chunks-progress')).toBe(wantProgress);
    expect(document.querySelectorAll('.builds-error-card')).toHaveLength(wantErrorCard ? 1 : 0);
    expect(document.querySelectorAll('.builds-empty-card')).toHaveLength(!wantErrorCard && data !== null && wantCards === 0 ? 1 : 0);
  });

  it('shows metrics, pill counts and each card with its badge, stats and timing', () => {
    seed(payload());
    render(<BuildsView />);
    expect([text('#builds-running-count'), text('#builds-queued-count'), text('#builds-completed-count')]).toEqual(['1', '1', '2']);
    expect([...document.querySelectorAll('button[data-variant="segmented"]')].map((p) => p.textContent)).toEqual(['ALL 4', 'RUNNING 1', 'QUEUED 1', 'COMPLETED 2']);
    expect(titles()).toEqual(['Kiosk refresh', 'Synapse hooks', 'Docs pass', 'Kiosk widgets']);
    // Base UI Progress.Root appends a visually-hidden <span role="presentation">x</span> for Safari/VoiceOver.
    const cardText = (id: string): string => {
      const clone = card(id).cloneNode(true) as HTMLElement;
      for (const el of clone.querySelectorAll('[role="progressbar"] > span[role="presentation"]')) el.remove();
      return (clone.textContent ?? '').trim();
    };
    expect(cardText('b-run')).toBe('RUNNINGaerial 50m 0sKiosk refreshSTART: 11/8 11:10am1 / 2 CHUNKS50%');
    expect(cardText('b-q')).toBe('QUEUEDaerial --Synapse hooksSTART: 11/8 10:00am0 / 1 CHUNKS0%');
    expect(cardText('b-done')).toBe('COMPLETEDaerial 18m 0sDocs passSTART: 11/8 9:10amEND: 9:28am1 / 1 CHUNKS100%');
    const runProgress = within(card('b-run')).getByRole('progressbar', { name: '1 / 2 CHUNKS' });
    expect(runProgress.getAttribute('aria-valuenow')).toBe('50');
    expect(card('b-fail').querySelector('.build-status-badge')?.classList.contains('status-failed')).toBe(true);
    expect((card('b-run').querySelector('.build-progress-bar-fill') as HTMLElement).style.width).toBe('50%');
    expect(card('b-run').querySelector('.build-progress-bar-fill')?.hasAttribute('data-active')).toBe(true);
    expect(card('b-run').querySelector('.ae-progress-shimmer-beam')).not.toBeNull();
  });

  it.each(['failed', 'cancelled'] as const)('disables active pulse and shimmer on a partially completed %s build', (status) => {
    const partial = build(`b-${status}`, status, 'Partial build', [
      chunk('c1', 0, 'merged', { started_at: at(8, 0), completed_at: at(8, 5) }),
      chunk('c2', 1, 'failed', { started_at: at(8, 5), completed_at: at(8, 6) }),
    ]);
    seed(payload([partial]));
    render(<BuildsView />);
    const fill = card(`b-${status}`).querySelector('.build-progress-bar-fill') as HTMLElement;
    expect(fill.style.width).toBe('50%');
    expect(fill.hasAttribute('data-active')).toBe(false);
    expect(fill.querySelector('.ae-progress-shimmer-beam')).toBeNull();
  });
});

describe('BuildsView filters', () => {
  it.each([
    { name: 'running pill', pill: 'RUNNING', query: '', want: ['Kiosk refresh'], results: 'SHOWING 1 / 4 BUILDS' },
    { name: 'queued pill', pill: 'QUEUED', query: '', want: ['Synapse hooks'], results: 'SHOWING 1 / 4 BUILDS' },
    { name: 'completed pill includes failed', pill: 'COMPLETED', query: '', want: ['Docs pass', 'Kiosk widgets'], results: 'SHOWING 2 / 4 BUILDS' },
    { name: 'search by title', pill: 'ALL', query: ' KIOSK ', want: ['Kiosk refresh', 'Kiosk widgets'], results: 'SHOWING 2 / 4 BUILDS' },
    { name: 'search by chunk repo', pill: 'ALL', query: 'acme/kiosk', want: ['Kiosk refresh'], results: 'SHOWING 1 / 4 BUILDS' },
    { name: 'pill and search combine', pill: 'COMPLETED', query: 'kiosk', want: ['Kiosk widgets'], results: 'SHOWING 1 / 4 BUILDS' },
    { name: 'no matches', pill: 'RUNNING', query: 'docs', want: [], results: 'SHOWING 0 / 4 BUILDS' },
  ])('$name', ({ pill: label, query, want, results }) => {
    seed(payload());
    render(<BuildsView />);
    fireEvent.click(pill(label));
    // Re-clicking the active pill keeps it selected.
    fireEvent.click(pill(label));
    fireEvent.change(search(), { target: { value: query } });
    expect(titles()).toEqual(want);
    expect(text('#builds-results-count')).toBe(results);
    expect(pill(label).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByText('No builds match your filters') !== null).toBe(want.length === 0);
  });

  it.each([
    { name: 'clear button', how: 'button' },
    { name: 'Escape in the search box', how: 'escape' },
  ])('clears the search with the $name', ({ how }) => {
    seed(payload());
    render(
      <>
        <Shortcuts tab="builds" />
        <BuildsView />
      </>,
    );
    fireEvent.change(search(), { target: { value: 'docs' } });
    expect(titles()).toEqual(['Docs pass']);
    if (how === 'button') {
      fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    } else {
      search().focus();
      fireEvent.keyDown(window, { key: 'Escape' });
    }
    expect(search().value).toBe('');
    expect(titles()).toHaveLength(4);
  });
});

describe('BuildsView data', () => {
  it('polls the queue every 5s while mounted and stops on unmount', async () => {
    fetchMock.mockImplementation(() => json(200, payload()));
    const { unmount } = render(<BuildsView />);
    await act(async () => {
      await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    });
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/builds');
    expect(titles()).toHaveLength(4);
    await act(async () => vi.advanceTimersByTime(5000));
    expect(fetchMock).toHaveBeenCalledTimes(2);
    unmount();
    await act(async () => vi.advanceTimersByTime(20_000));
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('SYNC BUILDS refetches now and records failures', async () => {
    // The mount poll settles first: a click while it is in flight joins it instead.
    seed(payload([QUEUED]));
    fetchMock.mockImplementation(() => json(200, payload([QUEUED, DONE])));
    render(<BuildsView />);
    await act(() => vi.waitFor(() => expect(titles()).toEqual(['Synapse hooks', 'Docs pass'])));
    fetchMock.mockImplementation(() => json(502, { error: 'vanadis down' }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Sync/ }));
      await vi.waitFor(() => expect(useConsoleStore.getState().builds.list.error).toBe('vanadis down'));
    });
    expect(screen.getByText('Reconnecting — showing cached data')).toBeTruthy();
    expect(screen.getByText('Reconnecting — showing cached data').closest('[data-tone="warn"]')?.getAttribute('role')).toBe('status');
  });
});

describe('BuildsView rendering cost', () => {
  it('an identical payload re-renders nothing; a changed build re-renders only its card', () => {
    seed(payload([QUEUED, DONE]));
    const renders: string[] = [];
    const onRender: ProfilerOnRenderCallback = (id) => renders.push(id);
    render(
      <Profiler id="builds" onRender={onRender}>
        <BuildsView />
      </Profiler>,
    );
    const doneCard = card('b-done');
    renders.length = 0;
    seed(payload([QUEUED, DONE]));
    expect(renders).toEqual([]);
    seed(payload([{ ...QUEUED, title: 'Synapse hooks v2' }, DONE]));
    expect(titles()).toEqual(['Synapse hooks v2', 'Docs pass']);
    expect(card('b-done')).toBe(doneCard);
  });

  it('only a running card ticks on the shared clock', async () => {
    seed(payload([RUN, DONE]));
    render(<BuildsView />);
    const doneText = text('[data-build-id="b-done"]');
    vi.setSystemTime(NOW + 61_000);
    await act(async () => vi.advanceTimersByTime(1000));
    expect(text('[data-build-id="b-run"] .build-duration-badge')).toBe('51m 2s');
    expect(text('[data-build-id="b-done"]')).toBe(doneText);
  });
});

describe('BuildCard expands inline DAG and opens chunk detail overlay', () => {
  it('uses a native button trigger without nested headings and toggles inline DAG expansion', () => {
    seed(payload());
    render(<BuildsView />);
    const target = card('b-q');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;
    expect(summary.tagName).toBe('BUTTON');
    expect(summary.querySelector('h1, h2, h3, h4, h5, h6')).toBeNull();
    expect(summary.querySelector('[role="progressbar"], .build-status-badge, .build-duration-badge, button, a')).toBeNull();
    expect(summary.textContent?.trim()).toBe('Synapse hooks');
    expect(summary.getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(summary);
    expect(target.classList.contains('expanded')).toBe(true);
    expect(summary.getAttribute('aria-expanded')).toBe('true');
    expect(target.querySelector('.build-card-dag') !== null).toBe(true);
    expect(useConsoleStore.getState().drawer.kind).toBe('closed');

    fireEvent.click(target.querySelector('.build-dag-node[data-chunk-id="q1"]') as Element);
    expect(useConsoleStore.getState().drawer).toEqual({ kind: 'build', id: 'b-q', chunkId: 'q1' });

    fireEvent.click(summary);
    expect(target.classList.contains('expanded')).toBe(false);
    expect(summary.getAttribute('aria-expanded')).toBe('false');
  });

  it('ignores non-activation keys and outer card container clicks', () => {
    seed(payload());
    render(<BuildsView />);
    const target = card('b-q');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;
    fireEvent.keyDown(summary, { key: 'a' });
    expect(target.classList.contains('expanded')).toBe(false);
    fireEvent.click(target);
    expect(target.classList.contains('expanded')).toBe(false);
  });

  it('fetches detail fallback when expanding a chunk-less build card and renders loading, error, and empty states', async () => {
    let rejectDetail: ((err: Error) => void) | null = null;
    fetchMock.mockImplementation((url: string) => {
      if (url === '/api/builds/b-empty') {
        return new Promise<Response>((_resolve, reject) => {
          rejectDetail = reject;
        });
      }
      return pending();
    });
    const chunkless = build('b-empty', 'queued', 'Chunkless Build', []);
    delete (chunkless as { chunks?: unknown }).chunks;
    seed(payload([chunkless]));
    render(<BuildsView />);

    const target = card('b-empty');
    act(() => {
      fireEvent.click(target.querySelector('.build-card-summary') as HTMLElement);
    });
    expect(target.querySelector('.overview-build-loading')?.textContent).toContain('LOADING BUILD CHUNKS...');
    expect(target.querySelector('.overview-build-loading [role="status"]')).not.toBeNull();

    await act(async () => {
      rejectDetail?.(new Error('detail failed'));
    });
    expect(target.querySelector('.overview-build-error')?.textContent).toContain('detail failed');
    expect(target.querySelector('.overview-build-error')?.getAttribute('role')).toBe('alert');

    // Seed empty detail response to verify NO CHUNKS REGISTERED state
    act(() =>
      useConsoleStore.getState().setBuildDetail({
        status: 'ok',
        build: chunkless,
        chunks: [],
      }),
    );
    expect(target.querySelector('.overview-build-empty')?.textContent).toBe('NO CHUNKS REGISTERED');
  });

  it('updates inline DAG when detail resolves for an expanded chunk-less build', async () => {
    let resolveDetail: ((res: Response) => void) | null = null;
    fetchMock.mockImplementation((url: string) => {
      if (url === '/api/builds/b-live') {
        return new Promise<Response>((resolve) => {
          resolveDetail = resolve;
        });
      }
      return pending();
    });

    const chunkless = build('b-live', 'running', 'Live Pipeline', []);
    delete (chunkless as { chunks?: unknown }).chunks;
    seed(payload([chunkless]));
    render(<BuildsView />);

    const target = card('b-live');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;
    act(() => {
      fireEvent.click(summary);
    });

    expect(target.querySelector('.overview-build-loading')).toBeTruthy();

    await act(async () => {
      resolveDetail?.(
        await json(200, {
          status: 'ok',
          build: chunkless,
          chunks: [chunk('c1', 0, 'pending', { title: 'First chunk' })],
        }),
      );
    });

    const node = target.querySelector('.build-dag-node[data-chunk-id="c1"]') as HTMLElement;
    expect(node).toBeTruthy();
    expect(node.classList.contains('node-status-pending')).toBe(true);
    expect(node.getAttribute('aria-label')).toContain('status PENDING');
  });

  it('does not duplicate detail requests when the drawer is open over an expanded chunk-less build card', async () => {
    let detailCalls = 0;
    fetchMock.mockImplementation((url: string) => {
      if (url === '/api/builds/b-race') {
        detailCalls++;
        return json(200, {
          status: 'ok',
          build: build('b-race', 'running', 'Race Build', []),
          chunks: [chunk('r1', 0, 'running', { title: 'First chunk' })],
        });
      }
      return pending();
    });

    const chunkless = build('b-race', 'running', 'Race Build', []);
    delete (chunkless as { chunks?: unknown }).chunks;
    seed(payload([chunkless]));
    render(
      <>
        <BuildsView />
        <BuildDetailPanel target={{ id: 'b-race' }} />
      </>
    );

    const target = card('b-race');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;

    await act(async () => {
      fireEvent.click(summary);
    });
    // Initial fetch from BuildDetailPanel (and joined by BuildCardInlineDag)
    expect(detailCalls).toBe(1);

    // Set drawer state to open for this build so BuildCardInlineDag detects open drawer
    act(() => {
      useConsoleStore.getState().openDrawer({ kind: 'build', id: 'b-race', chunkId: 'r1' });
    });

    // Advance by 5s polling interval
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });

    // Exactly 1 poll fired for the interval (from BuildDetailPanel), not duplicated by BuildCardInlineDag
    expect(detailCalls).toBe(2);
  });

  it('does not poll completed chunk-less builds once detail has settled', async () => {
    let detailCalls = 0;
    fetchMock.mockImplementation((url: string) => {
      if (url === '/api/builds/b-term') {
        detailCalls++;
        return json(200, {
          status: 'ok',
          build: build('b-term', 'completed', 'Finished Build', []),
          chunks: [chunk('t1', 0, 'merged', { title: 'Done chunk' })],
        });
      }
      return pending();
    });

    const chunkless = build('b-term', 'completed', 'Finished Build', []);
    delete (chunkless as { chunks?: unknown }).chunks;
    seed(payload([chunkless]));
    render(<BuildsView />);

    const target = card('b-term');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;

    await act(async () => {
      fireEvent.click(summary);
    });
    expect(detailCalls).toBe(1);

    // Advance by 10s (2 intervals)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10000);
    });

    expect(detailCalls).toBe(1);
  });

  it('prefers fresher inline list chunks over matching stale cached detail from an earlier drawer session', () => {
    useConsoleStore.getState().setBuildDetail({
      status: 'ok',
      build: build('b-stale', 'running', 'Stale Detail Build', []),
      chunks: [chunk('s1', 0, 'pending', { title: 'Stale chunk' })],
    });

    const freshBuild = build('b-stale', 'running', 'Stale Detail Build', [
      chunk('s1', 0, 'merged', { title: 'Stale chunk' }),
    ]);
    seed(payload([freshBuild]));
    render(<BuildsView />);

    const target = card('b-stale');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;
    fireEvent.click(summary);

    const node = target.querySelector('.build-dag-node[data-chunk-id="s1"]') as HTMLElement;
    expect(node).toBeTruthy();
    expect(node.classList.contains('node-status-merged')).toBe(true);
    expect(node.getAttribute('aria-label')).toContain('status MERGED');
  });

  it('refetches detail when re-expanding a chunkless build card rather than treating cached detail as terminal', async () => {
    const fetchCalls: string[] = [];
    fetchMock.mockImplementation((url: string) => {
      fetchCalls.push(url);
      if (url === '/api/builds/b-reexpand') {
        return json(200, {
          status: 'ok',
          build: build('b-reexpand', 'queued', 'Reexpand Build', []),
          chunks: [chunk('e1', 0, 'pending')],
        });
      }
      return pending();
    });

    const chunkless = build('b-reexpand', 'queued', 'Reexpand Build', []);
    delete (chunkless as { chunks?: unknown }).chunks;
    seed(payload([chunkless]));
    render(<BuildsView />);

    const target = card('b-reexpand');
    const summary = target.querySelector('.build-card-summary') as HTMLElement;

    // First expansion: fetches detail
    await act(async () => {
      fireEvent.click(summary);
    });
    expect(fetchCalls.filter((u) => u === '/api/builds/b-reexpand').length).toBe(1);

    // Collapse
    act(() => {
      fireEvent.click(summary);
    });
    expect(target.classList.contains('expanded')).toBe(false);

    // Re-expand: must refetch detail
    await act(async () => {
      fireEvent.click(summary);
    });
    expect(fetchCalls.filter((u) => u === '/api/builds/b-reexpand').length).toBe(2);
  });

  it('a card without an id does not expand or open a drawer', () => {
    seed(payload([build('', 'queued', 'Anonymous', [])]));
    render(<BuildsView />);
    const trigger = screen.getByRole('button', { name: 'Anonymous' });
    expect((trigger as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(trigger);
    expect(document.querySelector('.build-card.expanded')).toBeNull();
    expect(useConsoleStore.getState().drawer.kind).toBe('closed');
  });

  it('announces concise build results count instead of the whole grid and enables touch targets on filter pills', () => {
    seed(payload());
    render(<BuildsView />);
    expect(document.getElementById('builds-grid')?.hasAttribute('aria-live')).toBe(false);
    const results = document.getElementById('builds-results-count');
    expect(results?.getAttribute('role')).toBe('status');
    expect(results?.getAttribute('aria-live')).toBe('polite');
    expect(screen.getByRole('group', { name: 'Build Queue Filter Pills' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('region', { name: 'Build metrics' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Build queue' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Sync builds from Vanadis' })).toBeTruthy();
    expect([...document.querySelectorAll('kbd')].map((k) => k.textContent)).toContain('Esc');
  });

  it('marks skeleton cards aria-hidden while exposing a single loading status announcement', () => {
    render(<BuildsView />);
    const skeletons = document.querySelectorAll('[data-slot="build-skeleton"]');
    expect(skeletons).toHaveLength(4);
    for (const el of skeletons) {
      expect(el.getAttribute('aria-hidden')).toBe('true');
    }
    expect(document.getElementById('builds-grid')?.getAttribute('aria-busy')).toBe('true');
    expect(screen.getByText('Loading builds…').getAttribute('role')).toBe('status');
  });
});

// ---- detail drawer body ----

const DETAIL_BUILD = build('b-run', 'running', 'Kiosk refresh (live)', [], {
  shared_context: 'Layout: **ui** only.',
});
delete (DETAIL_BUILD as { chunks?: unknown }).chunks;
const DETAIL_CHUNKS: readonly VanadisChunkDTO[] = [
  chunk('r1', 0, 'merged', {
    pr_number: 41,
    repo: 'acme/kiosk',
    effort: 'low',
    instructions: '## Objective\n\n- keep the **budget**\n- add `tests`\n\n```ts\nconst ok = true;\n```',
    target_files: ['src/a.ts'],
    target_symbols: ['symbolA'],
    acceptance_criteria: ['Tests **pass**'],
  }),
  chunk('r2', 1, 'in_progress', { title: '' }),
];
const detailPayload = (b: VanadisBuildDTO = DETAIL_BUILD, chunks = DETAIL_CHUNKS): BuildDetailAPIResponse => ({
  status: 'ok',
  build: b,
  chunks: structuredClone(chunks),
});

const renderDetail = (id: string, chunkId?: string) =>
  render(<BuildDetailPanel target={{ id, ...(chunkId !== undefined ? { chunkId } : {}) }} />);

describe('BuildDetailPanel', () => {
  it('renders the queue entry at once, then the fetched detail', async () => {
    seed(payload());
    fetchMock.mockImplementation(() => json(200, detailPayload()));
    renderDetail('b-run');
    expect(screen.getByText('Kiosk refresh')).toBeTruthy();
    await act(async () => {
      await vi.waitFor(() => expect(screen.getByText('Kiosk refresh (live)')).toBeTruthy());
    });
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/builds/b-run');
    expect(text('.build-drawer-title-row')).toBe('RUNNINGTIER 2b-run');
    expect(text('.build-objective-text')).toBe('Ship kiosk refresh (live)');
    expect(document.querySelector('.build-context-box strong')?.textContent).toBe('ui');
    expect(text('.build-drawer-progress-bar .build-chunk-progress-label')).toBe('1 / 2 CHUNKS COMPLETED');
    expect(text('.chunks-section-title')).toBe('BUILD CHUNK DAG (2)');
    expect([...document.querySelectorAll('.chunk-title')].map((t) => t.textContent)).toEqual(['Chunk r1', 'Chunk 1']);
    expect([...document.querySelectorAll('.build-dag-node')].map((b) => [...b.classList].filter((c) => c === 'build-dag-node' || c.startsWith('node-status-')).join(' '))).toEqual([
      'build-dag-node node-status-merged',
      'build-dag-node node-status-in_progress',
    ]);
    expect([...document.querySelectorAll('.build-dag-node')].map((b) => b.getAttribute('aria-label'))).toEqual([
      'Chunk r1, chunk 0, status MERGED',
      'Chunk 1, chunk 1, status IN_PROGRESS',
    ]);
    fireEvent.click(document.querySelector('.build-dag-node[data-chunk-id="r1"]') as Element);
    expect([...document.querySelectorAll('.chunk-status-badge')].map((b) => [...b.classList].filter((c) => c === 'chunk-status-badge' || c.startsWith('chunk-status-')).join(' '))).toEqual([
      'chunk-status-badge chunk-status-merged',
    ]);
    expect(screen.getByRole('button', { name: 'Back to Build DAG' }).getAttribute('data-touch-target')).toBe('true');
    const prLink = screen.getByRole('link', { name: 'Open pull request #41 in a new tab' });
    expect(prLink.getAttribute('href')).toBe('https://github.com/acme/kiosk/pull/41');
    expect(prLink.querySelector('.min-h-11')).not.toBeNull();
    expect(document.querySelector('.chunk-instructions-details h5')).not.toBeNull();
    expect(document.querySelector('.build-dag-node[data-chunk-id="r1"]')?.getAttribute('aria-current')).toBe('true');
    expect(document.querySelector('.build-dag-node[data-chunk-id="r2"]')?.hasAttribute('aria-current')).toBe(false);
    expect([...document.querySelectorAll('.dag-node-port')].every((p) => p.classList.contains('z-[var(--ae-z-sticky)]') && !p.classList.contains('z-10'))).toBe(true);
    expect(screen.getByRole('region', { name: 'Build chunk dependency graph' }).getAttribute('tabindex')).toBe('0');
    expect(screen.getByRole('region', { name: 'Shared build context content' }).getAttribute('tabindex')).toBe('0');
    expect(screen.getByRole('heading', { name: 'Objective', level: 2 })).toBeTruthy();
    expect([...document.querySelectorAll('.chunk-instructions-box li')].map((li) => li.textContent)).toEqual(['keep the budget', 'add tests']);
    expect(document.querySelector('.chunk-instructions-box pre code')?.textContent).toBe('const ok = true;');
    expect([text('.file-tag'), text('.symbol-tag'), text('.chunk-criteria-list li')]).toEqual(['src/a.ts', 'symbolA', 'Tests pass']);
    expect(text('.chunk-effort-badge')).toBe('low');
  });

  it('polls while open, preserves collapsed chunk state across polls and stops on close', async () => {
    seed(payload());
    fetchMock.mockImplementation(() => json(200, detailPayload()));
    const { unmount } = renderDetail('b-run', 'r1');
    await act(async () => {
      await vi.waitFor(() => expect(screen.getByText('Kiosk refresh (live)')).toBeTruthy());
    });
    const details = document.querySelector('.chunk-instructions-details') as HTMLElement;
    const trigger = details.querySelector('.chunk-instructions-toggle') as HTMLElement;
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(details.hasAttribute('data-open')).toBe(true);
    fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(details.hasAttribute('data-open')).toBe(false);
    await act(async () => vi.advanceTimersByTime(5000));
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(document.querySelector('.chunk-instructions-details')).toBe(details);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(details.hasAttribute('data-open')).toBe(false);
    unmount();
    await act(async () => vi.advanceTimersByTime(20_000));
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it.each([
    { name: 'loading', fetchResult: 'pending', want: 'LOADING BUILD TELEMETRY // b-x...' },
    { name: 'failed', fetchResult: 'error', want: 'FAILED TO LOAD BUILD DETAILS' },
  ])('without a queue entry: $name', async ({ fetchResult, want }) => {
    if (fetchResult === 'error') fetchMock.mockImplementation(() => json(404, { error: 'no such build' }));
    renderDetail('b-x');
    await act(async () => {
      await vi.waitFor(() => expect(screen.getByText(want)).toBeTruthy());
    });
    expect(screen.queryByText('no such build') !== null).toBe(fetchResult === 'error');
  });

  it('renders the no-chunks state and falls back to defaults for a sparse build', async () => {
    const sparse = { ...DETAIL_BUILD, id: 'b-s', title: '', objective: '', tier: 0 };
    delete (sparse as { shared_context?: unknown }).shared_context;
    fetchMock.mockImplementation(() => json(200, detailPayload(sparse, [])));
    renderDetail('b-s');
    await act(async () => {
      await vi.waitFor(() => expect(screen.getByText('NO CHUNKS REGISTERED')).toBeTruthy());
    });
    expect(text('.build-drawer-title')).toBe('b-s');
    expect(text('.build-tier-badge')).toBe('TIER 0');
    expect(text('.build-objective-text')).toBe('No objective provided');
    expect(document.querySelector('.build-context-box')).toBeNull();
  });

  it('switching builds restarts the poll for the new id', async () => {
    seed(payload());
    const { rerender } = renderDetail('b-run');
    rerender(<BuildDetailPanel target={{ id: 'b-q' }} />);
    expect(fetchMock.mock.calls.map((c) => c[0])).toEqual(['/api/builds/b-run', '/api/builds/b-q']);
    expect(screen.getByText('Synapse hooks')).toBeTruthy();
  });

  it('gives the graph floor width matching dag.width in narrow viewports and color-codes nodes by status without badges', () => {
    const wideChunks: readonly VanadisChunkDTO[] = [
      chunk('w1', 0, 'in_progress', { title: 'First chunk', depends_on: [] }),
      chunk('w2', 1, 'ci_failed', { title: 'Second chunk', depends_on: [] }),
      chunk('w3', 2, 'completed', { title: 'Third chunk', depends_on: [] }),
      chunk('w4', 3, 'pending', { title: 'Fourth chunk', depends_on: [] }),
      chunk('w5', 4, 'deploy_failed', { title: 'Fifth chunk', depends_on: [] }),
      chunk('w6', 5, 'conflict', { title: 'Sixth chunk', depends_on: [] }),
    ];
    const { container } = render(
      <div style={{ width: '360px' }}>
        <BuildDagGraph buildId="b-wide" chunks={wideChunks} />
      </div>,
    );
    const graph = container.querySelector('.build-dag-graph') as HTMLElement;
    expect(graph).toBeTruthy();
    expect(graph.style.width).toBe('1410px');
    expect(graph.style.minWidth).toBe('1410px');

    const nodes = container.querySelectorAll('.build-dag-node');
    expect(nodes).toHaveLength(6);
    expect([...nodes].map((n) => [...n.classList].filter((c) => c === 'build-dag-node' || c.startsWith('node-status-')).join(' '))).toEqual([
      'build-dag-node node-status-in_progress',
      'build-dag-node node-status-ci_failed',
      'build-dag-node node-status-completed',
      'build-dag-node node-status-pending',
      'build-dag-node node-status-deploy_failed',
      'build-dag-node node-status-conflict',
    ]);
    expect([...nodes].map((n) => n.getAttribute('aria-label'))).toEqual([
      'First chunk, chunk 0, status IN_PROGRESS',
      'Second chunk, chunk 1, status CI_FAILED',
      'Third chunk, chunk 2, status COMPLETED',
      'Fourth chunk, chunk 3, status PENDING',
      'Fifth chunk, chunk 4, status DEPLOY_FAILED',
      'Sixth chunk, chunk 5, status CONFLICT',
    ]);
    for (const node of nodes) {
      const slot = node.parentElement as HTMLElement;
      const widthPct = Number.parseFloat(slot.style.width);
      const computedWidth = (widthPct / 100) * Number.parseFloat(graph.style.minWidth);
      expect(Math.round(computedWidth)).toBe(220);
      expect(node.querySelector('.chunk-status-badge')).toBeNull();
      expect(node.querySelector('.chunk-index-badge')).toBeNull();
    }
    const patternIds = [...container.querySelectorAll('pattern[id]')].map((p) => p.id);
    expect(patternIds).toHaveLength(1);
    const { container: second } = render(
      <BuildDagGraph buildId="b-wide" chunks={wideChunks} />,
    );
    const secondPatternIds = [...second.querySelectorAll('pattern[id]')].map((p) => p.id);
    expect(secondPatternIds[0]).not.toBe(patternIds[0]);
  });
});
