import { ApiError, apiBase } from './api';

export interface StartpageCard {
  readonly id: string;
  readonly name: string;
  readonly href: string;
  readonly icon?: string;
  readonly description?: string;
  readonly has_health: boolean;
  readonly widget_type?: string;
  readonly refresh_seconds?: number;
}

export interface StartpageGroup {
  readonly name: string;
  readonly order: number;
  readonly columns: number;
  readonly items: readonly StartpageCard[];
}

export interface StartpageBookmarkItem {
  readonly name: string;
  readonly abbr?: string;
  readonly href: string;
  readonly icon?: string;
  readonly description?: string;
}

export interface StartpageBookmarkGroup {
  readonly name: string;
  readonly order: number;
  readonly items: readonly StartpageBookmarkItem[];
}

export interface StartpageConfigResponse {
  readonly title: string;
  readonly weather_enabled: boolean;
  readonly groups: readonly StartpageGroup[];
  readonly bookmarks: readonly StartpageBookmarkGroup[];
}

export interface StartpageWeatherData {
  readonly status: string;
  readonly error?: string;
  readonly temperature: number;
  readonly apparent_temperature: number;
  readonly temp_high: number;
  readonly temp_low: number;
  readonly wind_speed: number;
  readonly weather_code: number;
  readonly condition: string;
  readonly units: string;
}

export interface StartpageHealthResult {
  readonly status: string;
  readonly status_code?: number;
  readonly latency_ms: number;
  readonly error?: string;
}

export interface StartpageWidgetRow {
  readonly label: string;
  readonly value: string;
  readonly tone?: string;
}

export interface StartpageWidgetResult {
  readonly type: string;
  readonly status: string;
  readonly error?: string;
  readonly rows?: readonly StartpageWidgetRow[];
  readonly html?: string;
}

export interface StartpageWidgetsResponse {
  readonly fetched_at: string;
  readonly weather?: StartpageWeatherData;
  readonly health: Readonly<Record<string, StartpageHealthResult>>;
  readonly widgets: Readonly<Record<string, StartpageWidgetResult>>;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function asString(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback;
}

function asOptionalString(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  return trimmed === '' ? undefined : trimmed;
}

function asID(value: unknown): string | null {
  if (typeof value === 'string') {
    const trimmed = value.trim();
    return trimmed === '' ? null : trimmed;
  }
  if (typeof value === 'number' && Number.isFinite(value)) {
    return String(value);
  }
  return null;
}

function asFiniteNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

function asBoolean(value: unknown, fallback = false): boolean {
  return typeof value === 'boolean' ? value : fallback;
}

function hasControlChars(s: string): boolean {
  for (let i = 0; i < s.length; i += 1) {
    const code = s.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/** Accepts safe relative paths (`/foo`, rejecting `//` and `/\`) and http(s) URLs with a host. */
export function isSafeStartpageHref(raw: string): boolean {
  const s = raw.trim();
  if (s === '' || hasControlChars(s)) return false;
  if (s.startsWith('/')) {
    return !s.startsWith('//') && !s.startsWith('/\\');
  }
  try {
    const parsed = new URL(s);
    if (parsed.hostname === '') return false;
    return parsed.protocol === 'https:' || parsed.protocol === 'http:';
  } catch {
    return false;
  }
}

export function isExternalHref(href: string): boolean {
  return href.startsWith('https://') || href.startsWith('http://');
}

function parseCard(raw: unknown): StartpageCard | null {
  if (!isRecord(raw)) return null;
  const id = asID(raw['id']);
  const name = asOptionalString(raw['name']);
  const href = asOptionalString(raw['href']);
  if (id === null || name === undefined || href === undefined || !isSafeStartpageHref(href)) {
    return null;
  }
  const icon = asOptionalString(raw['icon']);
  const description = asOptionalString(raw['description']);
  const widgetType = asOptionalString(raw['widget_type']);
  const refreshRaw = asFiniteNumber(raw['refresh_seconds']);
  const refreshSeconds = refreshRaw !== null && refreshRaw > 0 ? Math.round(refreshRaw) : undefined;
  return {
    id,
    name,
    href,
    has_health: asBoolean(raw['has_health']),
    ...(icon !== undefined ? { icon } : {}),
    ...(description !== undefined ? { description } : {}),
    ...(widgetType !== undefined ? { widget_type: widgetType } : {}),
    ...(refreshSeconds !== undefined ? { refresh_seconds: refreshSeconds } : {}),
  };
}

function parseGroup(raw: unknown): StartpageGroup | null {
  if (!isRecord(raw)) return null;
  const name = asOptionalString(raw['name']);
  if (name === undefined) return null;
  const order = asFiniteNumber(raw['order']) ?? 0;
  const colsRaw = asFiniteNumber(raw['columns']);
  const columns = colsRaw !== null && colsRaw >= 1 ? Math.min(4, Math.round(colsRaw)) : 3;
  const rawItems = Array.isArray(raw['items']) ? raw['items'] : [];
  const items: StartpageCard[] = [];
  for (const item of rawItems) {
    const parsed = parseCard(item);
    if (parsed !== null) items.push(parsed);
  }
  return { name, order, columns, items };
}

function parseBookmarkItem(raw: unknown): StartpageBookmarkItem | null {
  if (!isRecord(raw)) return null;
  const name = asOptionalString(raw['name']);
  const href = asOptionalString(raw['href']);
  if (name === undefined || href === undefined || !isSafeStartpageHref(href)) {
    return null;
  }
  const abbr = asOptionalString(raw['abbr']);
  const icon = asOptionalString(raw['icon']);
  const description = asOptionalString(raw['description']);
  return {
    name,
    href,
    ...(abbr !== undefined ? { abbr } : {}),
    ...(icon !== undefined ? { icon } : {}),
    ...(description !== undefined ? { description } : {}),
  };
}

function parseBookmarkGroup(raw: unknown): StartpageBookmarkGroup | null {
  if (!isRecord(raw)) return null;
  const name = asOptionalString(raw['name']);
  if (name === undefined) return null;
  const order = asFiniteNumber(raw['order']) ?? 0;
  const rawItems = Array.isArray(raw['items']) ? raw['items'] : [];
  const items: StartpageBookmarkItem[] = [];
  for (const item of rawItems) {
    const parsed = parseBookmarkItem(item);
    if (parsed !== null) items.push(parsed);
  }
  return { name, order, items };
}

/**
 * Postel's Law boundary parser for GET /api/startpage. Rejects malformed top-level envelopes so
 * API failures trigger error + Retry, while dropping only individual entries missing core fields.
 */
export function parseStartpageConfig(raw: unknown): StartpageConfigResponse {
  if (!isRecord(raw)) {
    throw new Error('Invalid startpage config response payload');
  }
  const rawGroups = Array.isArray(raw['groups']) ? raw['groups'] : [];
  const groups: StartpageGroup[] = [];
  for (const item of rawGroups) {
    const parsed = parseGroup(item);
    if (parsed !== null) groups.push(parsed);
  }
  const rawBookmarks = Array.isArray(raw['bookmarks']) ? raw['bookmarks'] : [];
  const bookmarks: StartpageBookmarkGroup[] = [];
  for (const item of rawBookmarks) {
    const parsed = parseBookmarkGroup(item);
    if (parsed !== null) bookmarks.push(parsed);
  }
  return {
    title: asOptionalString(raw['title']) ?? 'Aerial',
    weather_enabled: asBoolean(raw['weather_enabled']),
    groups,
    bookmarks,
  };
}

function parseWeather(raw: unknown): StartpageWeatherData | undefined {
  if (!isRecord(raw)) return undefined;
  const status = asOptionalString(raw['status']);
  if (status === undefined) return undefined;
  const error = asOptionalString(raw['error']);
  return {
    status,
    ...(error !== undefined ? { error } : {}),
    temperature: asFiniteNumber(raw['temperature']) ?? 0,
    apparent_temperature: asFiniteNumber(raw['apparent_temperature']) ?? 0,
    temp_high: asFiniteNumber(raw['temp_high']) ?? 0,
    temp_low: asFiniteNumber(raw['temp_low']) ?? 0,
    wind_speed: asFiniteNumber(raw['wind_speed']) ?? 0,
    weather_code: Math.round(asFiniteNumber(raw['weather_code']) ?? 0),
    condition: asString(raw['condition']),
    units: asOptionalString(raw['units']) ?? 'metric',
  };
}

function parseHealthResult(raw: unknown): StartpageHealthResult | null {
  if (!isRecord(raw)) return null;
  const status = asOptionalString(raw['status']);
  if (status === undefined) return null;
  const statusCode = asFiniteNumber(raw['status_code']);
  const error = asOptionalString(raw['error']);
  return {
    status,
    ...(statusCode !== null ? { status_code: Math.round(statusCode) } : {}),
    latency_ms: Math.max(0, Math.round(asFiniteNumber(raw['latency_ms']) ?? 0)),
    ...(error !== undefined ? { error } : {}),
  };
}

function parseWidgetRow(raw: unknown): StartpageWidgetRow | null {
  if (!isRecord(raw)) return null;
  const label = asOptionalString(raw['label']);
  if (label === undefined) return null;
  const valueRaw = raw['value'];
  const value =
    typeof valueRaw === 'string'
      ? valueRaw
      : typeof valueRaw === 'number' && Number.isFinite(valueRaw)
        ? String(valueRaw)
        : '';
  const tone = asOptionalString(raw['tone']);
  return {
    label,
    value,
    ...(tone !== undefined ? { tone } : {}),
  };
}

function parseWidgetResult(raw: unknown): StartpageWidgetResult | null {
  if (!isRecord(raw)) return null;
  const status = asOptionalString(raw['status']);
  if (status === undefined) return null;
  const type = asString(raw['type']);
  const error = asOptionalString(raw['error']);
  const html = typeof raw['html'] === 'string' ? raw['html'] : undefined;
  let rows: StartpageWidgetRow[] | undefined;
  if (Array.isArray(raw['rows'])) {
    const parsedRows: StartpageWidgetRow[] = [];
    for (const item of raw['rows']) {
      const parsed = parseWidgetRow(item);
      if (parsed !== null) parsedRows.push(parsed);
    }
    rows = parsedRows;
  }
  return {
    type,
    status,
    ...(error !== undefined ? { error } : {}),
    ...(rows !== undefined ? { rows } : {}),
    ...(html !== undefined ? { html } : {}),
  };
}

/**
 * Postel's Law boundary parser for GET /api/startpage/widgets. Rejects malformed top-level
 * envelopes and drops only individual invalid health or widget map entries.
 */
export function parseStartpageWidgets(raw: unknown): StartpageWidgetsResponse {
  if (!isRecord(raw)) {
    throw new Error('Invalid startpage widgets response payload');
  }
  const health: Record<string, StartpageHealthResult> = {};
  if (isRecord(raw['health'])) {
    for (const [key, value] of Object.entries(raw['health'])) {
      const parsed = parseHealthResult(value);
      if (parsed !== null) health[key] = parsed;
    }
  }
  const widgets: Record<string, StartpageWidgetResult> = {};
  if (isRecord(raw['widgets'])) {
    for (const [key, value] of Object.entries(raw['widgets'])) {
      const parsed = parseWidgetResult(value);
      if (parsed !== null) widgets[key] = parsed;
    }
  }
  const weather = parseWeather(raw['weather']);
  return {
    fetched_at: asString(raw['fetched_at']),
    ...(weather !== undefined ? { weather } : {}),
    health,
    widgets,
  };
}

function readErrorMessage(status: number, body: string): string {
  try {
    const parsed: unknown = JSON.parse(body);
    if (isRecord(parsed)) {
      const err = asOptionalString(parsed['error']);
      if (err !== undefined) return err;
    }
  } catch {
    // Non-JSON error bodies fall back to HTTP status line.
  }
  return `HTTP ${status}`;
}

export async function fetchStartpageConfig(signal: AbortSignal): Promise<StartpageConfigResponse> {
  const res = await fetch(`${apiBase(window.location.pathname)}/api/startpage`, { signal });
  if (!res.ok) throw new ApiError(res.status, readErrorMessage(res.status, await res.text()));
  const raw: unknown = await res.json();
  return parseStartpageConfig(raw);
}

export async function fetchStartpageWidgets(signal: AbortSignal): Promise<StartpageWidgetsResponse> {
  const res = await fetch(`${apiBase(window.location.pathname)}/api/startpage/widgets`, { signal });
  if (!res.ok) throw new ApiError(res.status, readErrorMessage(res.status, await res.text()));
  const raw: unknown = await res.json();
  return parseStartpageWidgets(raw);
}
