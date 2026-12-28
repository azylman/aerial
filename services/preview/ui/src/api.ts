export interface PreviewListItem {
  slug: string;
  title: string;
  url: string;
  created_at: string;
  expires_at: string;
}

export interface PreviewListResponse {
  has_storybook: boolean;
  items: PreviewListItem[];
}

export interface PreviewDetail {
  slug: string;
  title: string;
  app_url: string;
  pick_url: string;
  events_url: string;
  created_at: string;
  expires_at: string;
}

export interface PickPayload {
  option_id: string;
  label: string;
  note: string;
}

export interface PickMessage extends PickPayload {
  type: 'preview:pick';
}

export type PreviewRoute =
  | { kind: 'index' }
  | { kind: 'shell'; slug: string };

const RESERVED_SEGMENTS = new Set(['storybook', '_api', '_assets']);

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function nonEmptyString(value: unknown): string | null {
  if (typeof value !== 'string') return null;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : null;
}

function optionalString(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

export function isSafeSameOriginPath(url: string): boolean {
  return url.startsWith('/') && !url.startsWith('//');
}

export function parsePreviewListResponse(raw: unknown): PreviewListResponse {
  if (!isRecord(raw) || !Array.isArray(raw.items)) {
    throw new Error('Invalid previews response envelope');
  }
  const items: PreviewListItem[] = [];
  for (const entry of raw.items) {
    if (!isRecord(entry)) continue;
    const slug = nonEmptyString(entry.slug);
    const url = nonEmptyString(entry.url);
    if (slug === null || url === null || !isSafeSameOriginPath(url)) continue;
    const title = nonEmptyString(entry.title) ?? slug;
    items.push({
      slug,
      title,
      url,
      created_at: optionalString(entry.created_at),
      expires_at: optionalString(entry.expires_at),
    });
  }
  return {
    has_storybook: raw.has_storybook === true,
    items,
  };
}

export function parsePreviewDetail(raw: unknown): PreviewDetail {
  if (!isRecord(raw)) {
    throw new Error('Invalid preview detail response envelope');
  }
  const slug = nonEmptyString(raw.slug);
  const appUrl = nonEmptyString(raw.app_url);
  const pickUrl = nonEmptyString(raw.pick_url);
  const eventsUrl = nonEmptyString(raw.events_url);
  if (
    slug === null ||
    appUrl === null ||
    pickUrl === null ||
    eventsUrl === null ||
    !isSafeSameOriginPath(appUrl) ||
    !isSafeSameOriginPath(pickUrl) ||
    !isSafeSameOriginPath(eventsUrl)
  ) {
    throw new Error('Invalid preview detail fields');
  }
  return {
    slug,
    title: nonEmptyString(raw.title) ?? slug,
    app_url: appUrl,
    pick_url: pickUrl,
    events_url: eventsUrl,
    created_at: optionalString(raw.created_at),
    expires_at: optionalString(raw.expires_at),
  };
}

export function parsePickMessage(raw: unknown): PickMessage | null {
  if (!isRecord(raw) || raw.type !== 'preview:pick') return null;
  const optionId = nonEmptyString(raw.option_id);
  if (optionId === null) return null;
  return {
    type: 'preview:pick',
    option_id: optionId,
    label: typeof raw.label === 'string' ? raw.label.trim() : '',
    note: typeof raw.note === 'string' ? raw.note.trim() : '',
  };
}

export function parseRoute(pathname: string): PreviewRoute {
  const match = /^\/preview\/([^/]+)\/?$/.exec(pathname);
  const rawSlug = match?.[1];
  if (!rawSlug || RESERVED_SEGMENTS.has(rawSlug)) {
    return { kind: 'index' };
  }
  let decoded: string;
  try {
    decoded = decodeURIComponent(rawSlug);
  } catch {
    return { kind: 'index' };
  }
  if (!decoded || RESERVED_SEGMENTS.has(decoded)) {
    return { kind: 'index' };
  }
  return { kind: 'shell', slug: decoded };
}

export function formatAge(createdAt: string, nowMs: number): string {
  const parsed = Date.parse(createdAt);
  if (Number.isNaN(parsed)) return createdAt;
  const diffMs = nowMs - parsed;
  const minutes = Math.floor(diffMs / 60_000);
  if (minutes < 1) return 'just now';
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

export function formatRemaining(expiresAt: string, nowMs: number): { label: string; expired: boolean } {
  const parsed = Date.parse(expiresAt);
  if (Number.isNaN(parsed)) return { label: expiresAt, expired: false };
  const diffMs = parsed - nowMs;
  if (diffMs <= 0) return { label: 'expired', expired: true };
  const totalMinutes = Math.floor(diffMs / 60_000);
  if (totalMinutes < 1) return { label: '<1m left', expired: false };
  if (totalMinutes < 60) return { label: `${totalMinutes}m left`, expired: false };
  const totalHours = Math.floor(totalMinutes / 60);
  if (totalHours < 24) return { label: `${totalHours}h ${totalMinutes % 60}m left`, expired: false };
  return { label: `${Math.floor(totalHours / 24)}d ${totalHours % 24}h left`, expired: false };
}

async function readErrorMessage(resp: Response, fallback: string): Promise<string> {
  try {
    const body: unknown = await resp.json();
    if (isRecord(body)) {
      const msg = nonEmptyString(body.error);
      if (msg !== null) return msg;
    }
  } catch {
    // Ignore non-JSON error bodies.
  }
  return fallback;
}

function buildRequestInit(signal?: AbortSignal): RequestInit {
  if (signal !== undefined) {
    return { signal };
  }
  return {};
}

export async function fetchPreviews(signal?: AbortSignal): Promise<PreviewListResponse> {
  const resp = await fetch('/preview/_api/previews', buildRequestInit(signal));
  if (!resp.ok) {
    throw new ApiError(resp.status, await readErrorMessage(resp, `Failed to load previews (${resp.status})`));
  }
  const body: unknown = await resp.json();
  return parsePreviewListResponse(body);
}

export async function fetchPreview(slug: string, signal?: AbortSignal): Promise<PreviewDetail> {
  const resp = await fetch(`/preview/_api/previews/${encodeURIComponent(slug)}`, buildRequestInit(signal));
  if (!resp.ok) {
    throw new ApiError(resp.status, await readErrorMessage(resp, `Failed to load preview (${resp.status})`));
  }
  const body: unknown = await resp.json();
  return parsePreviewDetail(body);
}

export async function submitPick(pickUrl: string, payload: PickPayload, signal?: AbortSignal): Promise<void> {
  const init: RequestInit = {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  };
  if (signal !== undefined) {
    init.signal = signal;
  }
  const resp = await fetch(pickUrl, init);
  if (!resp.ok) {
    throw new ApiError(resp.status, await readErrorMessage(resp, `Pick failed (${resp.status})`));
  }
}
