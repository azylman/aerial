import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ApiError,
  apiBase,
  fetchBuildDetail,
  fetchBuilds,
  fetchEntityGraph,
  fetchFacts,
  fetchFactsCount,
  fetchScheduleRuns,
  fetchSchedules,
  fetchStatus,
} from './api';
import { raw, stubFetch } from '../test/fetch';

describe('apiBase', () => {
  it.each([
    { pathname: '/console/next/', want: '/console' },
    { pathname: '/console/next/memory', want: '/console' },
    { pathname: '/console/', want: '/console' },
    { pathname: '/console', want: '/console' },
    { pathname: '/next/', want: '' },
    { pathname: '/', want: '' },
    { pathname: '', want: '' },
    { pathname: '/consoles/next/', want: '' },
  ])('$pathname -> "$want"', ({ pathname, want }) => {
    expect(apiBase(pathname)).toBe(want);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
});

const OK_BODY = '{"status":"ok"}';

const FETCHERS = { fetchStatus, fetchFacts, fetchFactsCount, fetchSchedules, fetchScheduleRuns, fetchBuilds } as const;

describe('typed fetchers', () => {
  it.each([
    { name: 'fetchStatus', fetcher: 'fetchStatus' as const, pathname: '/console/next/', wantURL: '/console/api/status' },
    { name: 'fetchStatus at root', fetcher: 'fetchStatus' as const, pathname: '/next/', wantURL: '/api/status' },
    { name: 'fetchFacts', fetcher: 'fetchFacts' as const, pathname: '/console/next/', wantURL: '/console/api/facts' },
    { name: 'fetchFactsCount', fetcher: 'fetchFactsCount' as const, pathname: '/console/next/', wantURL: '/console/api/facts?limit=1' },
    { name: 'fetchSchedules', fetcher: 'fetchSchedules' as const, pathname: '/console/next/', wantURL: '/console/api/schedules' },
    {
      name: 'fetchScheduleRuns',
      fetcher: 'fetchScheduleRuns' as const,
      pathname: '/console/next/',
      wantURL: '/console/api/schedules/runs?limit=50&offset=0',
    },
    { name: 'fetchBuilds', fetcher: 'fetchBuilds' as const, pathname: '/console/next/builds', wantURL: '/console/api/builds' },
    { name: 'fetchStatus with agent', fetcher: 'fetchStatus' as const, pathname: '/console/next/', agent: 'agent-alpha', wantURL: '/console/api/status?agent=agent-alpha' },
    { name: 'fetchFacts with agent', fetcher: 'fetchFacts' as const, pathname: '/console/next/', agent: 'agent-beta', wantURL: '/console/api/facts?agent=agent-beta' },
    { name: 'fetchFactsCount with agent', fetcher: 'fetchFactsCount' as const, pathname: '/console/next/', agent: 'agent-beta', wantURL: '/console/api/facts?limit=1&agent=agent-beta' },
    { name: 'fetchSchedules with agent', fetcher: 'fetchSchedules' as const, pathname: '/console/next/', agent: 'aerial', wantURL: '/console/api/schedules?agent=aerial' },
    {
      name: 'fetchScheduleRuns with agent',
      fetcher: 'fetchScheduleRuns' as const,
      pathname: '/console/next/',
      agent: 'agent-alpha',
      wantURL: '/console/api/schedules/runs?limit=50&offset=0&agent=agent-alpha',
    },
    { name: 'fetchBuilds with agent', fetcher: 'fetchBuilds' as const, pathname: '/console/next/builds', agent: 'agent-beta', wantURL: '/console/api/builds?agent=agent-beta' },
  ])('$name requests $wantURL', async ({ fetcher, pathname, agent, wantURL }) => {
    window.history.replaceState(null, '', pathname);
    const fetchMock = stubFetch(() => raw(200, OK_BODY));
    const controller = new AbortController();

    await expect(FETCHERS[fetcher](controller.signal, agent)).resolves.toEqual({ status: 'ok' });
    expect(fetchMock).toHaveBeenCalledWith(wantURL, { signal: controller.signal });
  });

  it.each([
    { id: 'build-1', wantURL: '/console/api/builds/build-1' },
    { id: 'a/b c', wantURL: '/console/api/builds/a%2Fb%20c' },
  ])('fetchBuildDetail($id) requests $wantURL', async ({ id, wantURL }) => {
    window.history.replaceState(null, '', '/console/next/');
    const fetchMock = stubFetch(() => raw(200, OK_BODY));
    const controller = new AbortController();

    await expect(fetchBuildDetail(id, controller.signal)).resolves.toEqual({ status: 'ok' });
    expect(fetchMock).toHaveBeenCalledWith(wantURL, { signal: controller.signal });
  });

  it.each([
    { status: 404, body: '{"status":"error","error":"Build not found","chunks":[]}', wantMessage: 'Build not found' },
    { status: 503, body: '{"status":"degraded","error":""}', wantMessage: 'HTTP 503' },
    { status: 502, body: '<html>bad gateway</html>', wantMessage: 'HTTP 502' },
    { status: 500, body: '["not","an","object"]', wantMessage: 'HTTP 500' },
    { status: 500, body: 'null', wantMessage: 'HTTP 500' },
    { status: 405, body: '{"error":42}', wantMessage: 'HTTP 405' },
  ])('non-2xx $status rejects with ApiError "$wantMessage"', async ({ status, body, wantMessage }) => {
    stubFetch(() => raw(status, body));

    const err: unknown = await fetchBuildDetail('x', new AbortController().signal).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ name: 'ApiError', status, message: wantMessage });
  });

  it('propagates aborts without wrapping', async () => {
    const controller = new AbortController();
    stubFetch(async (_url, init) => {
      init?.signal?.throwIfAborted();
      return new Response(OK_BODY);
    });
    controller.abort();

    const err: unknown = await fetchStatus(controller.signal).catch((e: unknown) => e);
    expect(err).not.toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ name: 'AbortError' });
  });

  it('fetchEntityGraph normalizes payload and respects apiBase', async () => {
    window.history.replaceState(null, '', '/console/next/memory');
    const body = JSON.stringify({
      status: 'ok',
      entities: [
        {
          id: 3,
          canonical_name: 'Ayda',
          kind: 'family',
          summary: 'Daughter',
          source_agent: 'aerial',
          aliases: ['Ayda Z', 42, ''],
          facts: [
            {
              id: 12,
              entity_id: 3,
              fact_id: 161,
              fact_text: 'Attends daycare.',
              source_thread_id: '',
              created_at: '2026-12-18T02:35:00Z',
              updated_at: '2026-12-18T02:35:00Z',
            },
            { bad: true },
          ],
          updated_at: '2026-12-18T02:49:18Z',
        },
        { id: 'bad' },
      ],
      edges: [
        {
          id: 19,
          source_entity_id: 1,
          target_entity_id: 3,
          source_name: 'Alex',
          target_name: 'Ayda',
          relation: 'parent_of',
          notes: 'Daughter',
          updated_at: '2026-12-18T02:49:15Z',
        },
      ],
    });
    const fetchMock = stubFetch(() => raw(200, body));
    const controller = new AbortController();

    const result = await fetchEntityGraph(controller.signal);
    expect(fetchMock).toHaveBeenCalledWith('/console/api/entities/graph', { signal: controller.signal });
    expect(result.status).toBe('ok');
    expect(result.entities).toHaveLength(1);
    expect(result.entities[0]?.aliases).toEqual(['Ayda Z']);
    expect(result.entities[0]?.facts).toHaveLength(1);
    expect(result.edges).toHaveLength(1);
  });

  it('fetchEntityGraph rejects non-object JSON payloads', async () => {
    stubFetch(() => raw(200, 'null'));
    await expect(fetchEntityGraph(new AbortController().signal)).rejects.toThrow('Invalid entity graph response payload');
  });

  it('fetchEntityGraph handles non-2xx errors and optional/malformed fields', async () => {
    stubFetch(() => raw(503, '{"status":"degraded","error":"coven down"}'));
    await expect(fetchEntityGraph(new AbortController().signal)).rejects.toMatchObject({
      name: 'ApiError',
      status: 503,
      message: 'coven down',
    });

    stubFetch(() =>
      raw(
        200,
        JSON.stringify({
          status: 'degraded',
          error: 'partial',
          entities: [null, { id: 5, canonical_name: 'Solo', aliases: null, facts: [null] }],
          edges: [null, { id: 1, source_entity_id: 1, target_entity_id: 2, relation: '' }],
        }),
      ),
    );
    const res = await fetchEntityGraph(new AbortController().signal);
    expect(res.error).toBe('partial');
    expect(res.entities).toHaveLength(1);
    expect(res.entities[0]?.kind).toBe('other');
    expect(res.edges).toHaveLength(0);
  });
});
