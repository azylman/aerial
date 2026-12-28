import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ApiError,
  fetchPreview,
  fetchPreviews,
  formatAge,
  formatRemaining,
  isSafeSameOriginPath,
  parsePickMessage,
  parsePreviewDetail,
  parsePreviewListResponse,
  parseRoute,
  submitPick,
} from './api';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('isSafeSameOriginPath', () => {
  it('accepts root-relative paths and rejects protocol-relative or external URLs', () => {
    expect(isSafeSameOriginPath('/preview/demo/')).toBe(true);
    expect(isSafeSameOriginPath('/preview/storybook/')).toBe(true);
    expect(isSafeSameOriginPath('//evil.example/x')).toBe(false);
    expect(isSafeSameOriginPath('https://evil.example/x')).toBe(false);
    expect(isSafeSameOriginPath('javascript:alert(1)')).toBe(false);
  });
});

describe('parsePreviewListResponse', () => {
  it('parses valid envelopes, applies defaults, and drops invalid items', () => {
    const parsed = parsePreviewListResponse({
      has_storybook: true,
      items: [
        {
          slug: 'demo',
          title: 'Demo App',
          url: '/preview/demo/',
          created_at: '2026-12-27T12:00:00Z',
          expires_at: '2026-12-28T12:00:00Z',
          extra: 123,
        },
        {
          slug: 'untitled',
          title: '   ',
          url: '/preview/untitled/',
        },
        { slug: 'bad-url', url: '//evil.example/' },
        { slug: '', url: '/preview/empty/' },
        null,
        'not-an-object',
      ],
    });
    expect(parsed).toEqual({
      has_storybook: true,
      items: [
        {
          slug: 'demo',
          title: 'Demo App',
          url: '/preview/demo/',
          created_at: '2026-12-27T12:00:00Z',
          expires_at: '2026-12-28T12:00:00Z',
        },
        {
          slug: 'untitled',
          title: 'untitled',
          url: '/preview/untitled/',
          created_at: '',
          expires_at: '',
        },
      ],
    });
    expect(parsePreviewListResponse({ items: [] })).toEqual({ has_storybook: false, items: [] });
  });

  it('rejects broken top-level envelopes', () => {
    expect(() => parsePreviewListResponse(null)).toThrow('Invalid previews response envelope');
    expect(() => parsePreviewListResponse([])).toThrow('Invalid previews response envelope');
    expect(() => parsePreviewListResponse({ has_storybook: true })).toThrow('Invalid previews response envelope');
  });
});

describe('parsePreviewDetail', () => {
  it('parses valid detail payloads and defaults missing title/timestamps', () => {
    expect(
      parsePreviewDetail({
        slug: 'demo',
        app_url: '/preview/demo/app/',
        pick_url: '/preview/demo/pick',
        events_url: '/preview/demo/events',
      }),
    ).toEqual({
      slug: 'demo',
      title: 'demo',
      app_url: '/preview/demo/app/',
      pick_url: '/preview/demo/pick',
      events_url: '/preview/demo/events',
      created_at: '',
      expires_at: '',
    });

    expect(
      parsePreviewDetail({
        slug: 'demo',
        title: 'My Demo',
        app_url: '/preview/demo/app/',
        pick_url: '/preview/demo/pick',
        events_url: '/preview/demo/events',
        created_at: '2026-12-27T12:00:00Z',
        expires_at: '2026-12-27T15:00:00Z',
      }).title,
    ).toBe('My Demo');
  });

  it('rejects broken envelopes or unsafe URLs', () => {
    expect(() => parsePreviewDetail(null)).toThrow('Invalid preview detail response envelope');
    expect(() =>
      parsePreviewDetail({
        slug: 'demo',
        app_url: 'javascript:alert(1)',
        pick_url: '/preview/demo/pick',
        events_url: '/preview/demo/events',
      }),
    ).toThrow('Invalid preview detail fields');
    expect(() => parsePreviewDetail({ slug: 'demo' })).toThrow('Invalid preview detail fields');
  });
});

describe('parsePickMessage', () => {
  it('accepts valid pick messages and ignores malformed payloads', () => {
    expect(
      parsePickMessage({ type: 'preview:pick', option_id: ' opt-a ', label: ' Option A ', note: ' clean ' }),
    ).toEqual({
      type: 'preview:pick',
      option_id: 'opt-a',
      label: 'Option A',
      note: 'clean',
    });
    expect(parsePickMessage({ type: 'preview:pick', option_id: 'opt-b', label: 42, note: null })).toEqual({
      type: 'preview:pick',
      option_id: 'opt-b',
      label: '',
      note: '',
    });
    expect(parsePickMessage(null)).toBeNull();
    expect(parsePickMessage({ type: 'other', option_id: 'opt-a' })).toBeNull();
    expect(parsePickMessage({ type: 'preview:pick', option_id: '   ' })).toBeNull();
    expect(parsePickMessage({ type: 'preview:pick', option_id: 123 })).toBeNull();
  });
});

describe('parseRoute', () => {
  it('routes index, shell, and reserved paths', () => {
    expect(parseRoute('/preview/')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/storybook')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/storybook/')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/%73torybook/')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/_api/previews')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/_assets/app.js')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/%E0%A4%A/')).toEqual({ kind: 'index' });
    expect(parseRoute('/preview/demo')).toEqual({ kind: 'shell', slug: 'demo' });
    expect(parseRoute('/preview/demo/')).toEqual({ kind: 'shell', slug: 'demo' });
    expect(parseRoute('/preview/my-demo-2/')).toEqual({ kind: 'shell', slug: 'my-demo-2' });
    expect(parseRoute('/other')).toEqual({ kind: 'index' });
  });
});

describe('formatAge and formatRemaining', () => {
  const now = Date.parse('2026-12-27T12:00:00Z');

  it('formats ages across all buckets and falls back on unparseable values', () => {
    expect(formatAge('2026-12-27T11:59:40Z', now)).toBe('just now');
    expect(formatAge('2026-12-27T11:45:00Z', now)).toBe('15m ago');
    expect(formatAge('2026-12-27T07:00:00Z', now)).toBe('5h ago');
    expect(formatAge('2026-12-25T12:00:00Z', now)).toBe('2d ago');
    expect(formatAge('not-a-date', now)).toBe('not-a-date');
  });

  it('formats remaining TTL across all buckets and falls back on unparseable values', () => {
    expect(formatRemaining('2026-12-27T11:59:00Z', now)).toEqual({ label: 'expired', expired: true });
    expect(formatRemaining('2026-12-27T12:00:30Z', now)).toEqual({ label: '<1m left', expired: false });
    expect(formatRemaining('2026-12-27T12:45:00Z', now)).toEqual({ label: '45m left', expired: false });
    expect(formatRemaining('2026-12-27T18:10:00Z', now)).toEqual({ label: '6h 10m left', expired: false });
    expect(formatRemaining('2026-12-29T14:00:00Z', now)).toEqual({ label: '2d 2h left', expired: false });
    expect(formatRemaining('bad-date', now)).toEqual({ label: 'bad-date', expired: false });
  });
});

describe('HTTP clients', () => {
  it('fetches preview list and surfaces JSON or fallback errors', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      new Response(JSON.stringify({ has_storybook: true, items: [] }), { status: 200 }),
    );
    vi.stubGlobal('fetch', fetchMock);
    const controller = new AbortController();
    const res = await fetchPreviews(controller.signal);
    expect(res).toEqual({ has_storybook: true, items: [] });
    expect(fetchMock).toHaveBeenCalledWith('/preview/_api/previews', { signal: controller.signal });

    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ error: 'boom' }), { status: 500 }));
    await expect(fetchPreviews()).rejects.toMatchObject({ name: 'ApiError', status: 500, message: 'boom' });

    fetchMock.mockResolvedValueOnce(new Response('not json', { status: 502 }));
    await expect(fetchPreviews()).rejects.toMatchObject({
      name: 'ApiError',
      status: 502,
      message: 'Failed to load previews (502)',
    });

    fetchMock.mockResolvedValueOnce(new Response('"string error"', { status: 503 }));
    await expect(fetchPreviews()).rejects.toMatchObject({
      name: 'ApiError',
      status: 503,
      message: 'Failed to load previews (503)',
    });
  });

  it('fetches preview detail and handles error status codes', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          slug: 'demo',
          title: 'Demo',
          app_url: '/preview/demo/app/',
          pick_url: '/preview/demo/pick',
          events_url: '/preview/demo/events',
        }),
        { status: 200 },
      ),
    );
    vi.stubGlobal('fetch', fetchMock);
    const detail = await fetchPreview('demo');
    expect(detail.slug).toBe('demo');

    const controller = new AbortController();
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({}), { status: 404 }));
    await expect(fetchPreview('missing', controller.signal)).rejects.toBeInstanceOf(ApiError);
  });

  it('posts pick payloads and throws ApiError on failure', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(new Response('{}', { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const controller = new AbortController();
    await submitPick('/preview/demo/pick', { option_id: 'a', label: 'A', note: '' }, controller.signal);
    expect(fetchMock).toHaveBeenCalledWith('/preview/demo/pick', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ option_id: 'a', label: 'A', note: '' }),
      signal: controller.signal,
    });

    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ error: 'denied' }), { status: 400 }));
    await expect(submitPick('/preview/demo/pick', { option_id: 'a', label: '', note: '' })).rejects.toMatchObject({
      status: 400,
      message: 'denied',
    });

    fetchMock.mockResolvedValueOnce(new Response('oops', { status: 503 }));
    await expect(submitPick('/preview/demo/pick', { option_id: 'a', label: '', note: '' })).rejects.toMatchObject({
      status: 503,
      message: 'Pick failed (503)',
    });
  });
});
