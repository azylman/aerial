import { useCallback, useEffect, useSyncExternalStore } from 'react';

export type AerialThemeMode = 'light' | 'dark' | 'auto';
export type ResolvedAerialTheme = 'light' | 'dark';

export const AERIAL_THEME_COLORS: Readonly<Record<ResolvedAerialTheme, string>> = {
  dark: '#181825',
  light: '#eff1f5',
} as const;

export interface UseAerialThemeResult {
  readonly theme: AerialThemeMode;
  readonly resolvedTheme: ResolvedAerialTheme;
  readonly setTheme: (theme: AerialThemeMode) => void;
  readonly toggleTheme: () => void;
}

interface AerialThemeGlobal {
  get: (appStorageKey?: string) => ResolvedAerialTheme;
  set: (theme: ResolvedAerialTheme) => void;
  subscribe: (listener: (theme: ResolvedAerialTheme) => void) => () => void;
}

const COOKIE_NAME = 'theme';
const STORAGE_KEY = 'aerial-theme';
const MODE_STORAGE_KEY = 'aerial-theme-mode';
const MAX_AGE_SECONDS = 31_536_000;
const PROBE_COOKIE = '__aerial_theme_probe';
const THEME_COOKIE_RE = /(?:^|;\s*)theme=(dark|light)(?=;|\s|$)/;
const MEDIA_QUERY = '(prefers-color-scheme: dark)';
const SERVER_SNAPSHOT = 'dark:dark';

const listeners = new Set<() => void>();
let detachExternalListeners: (() => void) | null = null;
let cachedDomainHost: string | null = null;
let cachedDomain = '';
let isInternalSync = false;
let signalledResolved: ResolvedAerialTheme | null = null;

function normalizeResolved(value: string | null | undefined): ResolvedAerialTheme | null {
  return value === 'dark' || value === 'light' ? value : null;
}

function normalizeMode(value: string | null | undefined): AerialThemeMode | null {
  return value === 'dark' || value === 'light' || value === 'auto' ? value : null;
}

function getAerialThemeGlobal(): AerialThemeGlobal | null {
  if (typeof window === 'undefined') return null;
  const candidate = (window as unknown as { AerialTheme?: Partial<AerialThemeGlobal> }).AerialTheme;
  if (
    candidate &&
    typeof candidate.get === 'function' &&
    typeof candidate.set === 'function' &&
    typeof candidate.subscribe === 'function'
  ) {
    return candidate as AerialThemeGlobal;
  }
  return null;
}

function parseThemeCookie(cookieString: string): ResolvedAerialTheme | null {
  const match = THEME_COOKIE_RE.exec(cookieString);
  return normalizeResolved(match?.[1]);
}

function countThemeCookies(cookieString: string): number {
  if (cookieString === '') return 0;
  let count = 0;
  for (const part of cookieString.split(';')) {
    const entry = part.trim();
    const eq = entry.indexOf('=');
    if (eq !== -1 && entry.slice(0, eq) === COOKIE_NAME) count += 1;
  }
  return count;
}

function isIPAddress(hostname: string): boolean {
  return (
    /^\d{1,3}(\.\d{1,3}){3}$/.test(hostname) ||
    hostname.includes(':') ||
    hostname.startsWith('[')
  );
}

function candidateCookieDomains(hostname: string): string[] {
  const host = hostname.toLowerCase().replace(/\.$/, '');
  if (host === '' || host === 'localhost' || isIPAddress(host)) return [];
  const labels = host.split('.');
  const out: string[] = [];
  for (let n = 2; n <= labels.length; n += 1) {
    out.push(labels.slice(labels.length - n).join('.'));
  }
  return out;
}

function isSecureContext(): boolean {
  return typeof window !== 'undefined' && window.location.protocol === 'https:';
}

function probeAccepts(domain: string): boolean {
  const tail = `; domain=${domain}; path=/; samesite=lax${isSecureContext() ? '; secure' : ''}`;
  try {
    document.cookie = `${PROBE_COOKIE}=1; max-age=10${tail}`;
    const ok = new RegExp(`(?:^|;\\s*)${PROBE_COOKIE}=1(?:;|$)`).test(document.cookie);
    if (ok) {
      document.cookie = `${PROBE_COOKIE}=; max-age=0${tail}`;
    }
    return ok;
  } catch {
    return false;
  }
}

function getSharedDomain(): string {
  const hostname = window.location.hostname;
  if (cachedDomainHost === hostname) return cachedDomain;
  const found = candidateCookieDomains(hostname).find((domain) => probeAccepts(domain)) ?? '';
  cachedDomainHost = hostname;
  cachedDomain = found;
  return found;
}

function serializeThemeCookie(theme: ResolvedAerialTheme, domain: string, secure: boolean): string {
  let cookie = `${COOKIE_NAME}=${theme}; path=/; max-age=${MAX_AGE_SECONDS}; samesite=lax`;
  if (domain) cookie += `; domain=${domain}`;
  if (secure) cookie += '; secure';
  return cookie;
}

function readCookies(): string {
  try {
    return document.cookie;
  } catch {
    return '';
  }
}

function readStorage(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStorage(key: string, value: string): void {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    // Storage may be disabled or full; cookie/DOM state still applies.
  }
}

function removeStorage(key: string): void {
  try {
    window.localStorage.removeItem(key);
  } catch {
    // Storage may be disabled in restricted contexts.
  }
}

function prefersDark(): boolean | undefined {
  try {
    return typeof window.matchMedia === 'function'
      ? window.matchMedia(MEDIA_QUERY).matches
      : undefined;
  } catch {
    return undefined;
  }
}

function resolveFromPreference(): ResolvedAerialTheme {
  return prefersDark() === false ? 'light' : 'dark';
}

function writeThemeCookie(theme: ResolvedAerialTheme): void {
  try {
    document.cookie = serializeThemeCookie(theme, getSharedDomain(), isSecureContext());
  } catch {
    // Cookies may be blocked.
  }
}

function repairDuplicateCookies(): void {
  const before = readCookies();
  if (countThemeCookies(before) <= 1) return;
  const fallback = parseThemeCookie(before);
  try {
    document.cookie = `${COOKIE_NAME}=; path=/; max-age=0`;
  } catch {
    return;
  }
  const resolved = parseThemeCookie(readCookies()) ?? fallback;
  if (resolved) writeThemeCookie(resolved);
}

function readResolvedTheme(): ResolvedAerialTheme {
  const globalTheme = getAerialThemeGlobal();
  if (globalTheme) {
    return normalizeResolved(globalTheme.get(STORAGE_KEY)) ?? resolveFromPreference();
  }
  const fromCookie = parseThemeCookie(readCookies());
  if (fromCookie !== null) return fromCookie;
  const fromStore = normalizeResolved(readStorage(STORAGE_KEY));
  if (fromStore !== null) return fromStore;
  return resolveFromPreference();
}

function readState(): { mode: AerialThemeMode; resolved: ResolvedAerialTheme } {
  if (typeof document === 'undefined' || typeof window === 'undefined') {
    return { mode: 'dark', resolved: 'dark' };
  }
  const storedMode = normalizeMode(readStorage(MODE_STORAGE_KEY));
  if (storedMode === 'auto') {
    return { mode: 'auto', resolved: resolveFromPreference() };
  }
  const resolved = signalledResolved ?? readResolvedTheme();
  return { mode: resolved, resolved };
}

function getSnapshot(): string {
  const { mode, resolved } = readState();
  return `${mode}:${resolved}`;
}

function parseSnapshot(snapshot: string): {
  mode: AerialThemeMode;
  resolved: ResolvedAerialTheme;
} {
  const [rawMode, rawResolved] = snapshot.split(':');
  return {
    mode: normalizeMode(rawMode) ?? 'dark',
    resolved: normalizeResolved(rawResolved) ?? 'dark',
  };
}

function getServerSnapshot(): string {
  return SERVER_SNAPSHOT;
}

function applyDocumentTheme(theme: ResolvedAerialTheme): void {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  root.dataset.theme = theme;
  root.style.colorScheme = theme;
  // Clear an opposing class-based theme marker so html.light/html.dark and
  // @custom-variant dark cannot override data-theme.
  root.classList.remove(theme === 'light' ? 'dark' : 'light');
  const metas = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]');
  if (metas.length === 0 && document.head) {
    const meta = document.createElement('meta');
    meta.name = 'theme-color';
    meta.content = AERIAL_THEME_COLORS[theme];
    document.head.appendChild(meta);
    return;
  }
  for (const meta of metas) {
    meta.content = AERIAL_THEME_COLORS[theme];
  }
}

function persistResolvedTheme(theme: ResolvedAerialTheme): void {
  const globalTheme = getAerialThemeGlobal();
  if (globalTheme) {
    // Delegate persistence to window.AerialTheme so production (aerial-theme.js)
    // writes cookie + localStorage while Storybook's in-memory shim stays isolated.
    globalTheme.set(theme);
    return;
  }
  repairDuplicateCookies();
  if (parseThemeCookie(readCookies()) !== theme) {
    writeThemeCookie(theme);
  }
  writeStorage(STORAGE_KEY, theme);
}

function notifyAll(): void {
  const { resolved } = readState();
  applyDocumentTheme(resolved);
  for (const listener of [...listeners]) {
    listener();
  }
}

function attachExternalListeners(): () => void {
  const globalTheme = getAerialThemeGlobal();
  const unsubGlobal = globalTheme
    ? globalTheme.subscribe((theme) => {
        if (isInternalSync) return;
        const signalled = normalizeResolved(theme);
        if (readStorage(MODE_STORAGE_KEY) === 'auto') {
          if (signalled === null || signalled === resolveFromPreference()) {
            notifyAll();
            return;
          }
          // Opposite theme signalled by another subdomain/app supersedes local auto mode.
          removeStorage(MODE_STORAGE_KEY);
        }
        signalledResolved = signalled;
        notifyAll();
      })
    : null;

  const onStorage = (event: StorageEvent) => {
    if (event.key === MODE_STORAGE_KEY) {
      signalledResolved = null;
      notifyAll();
      return;
    }
    if (event.key === STORAGE_KEY) {
      // Preserve auto mode when another same-origin tab writes the resolved theme for auto;
      // explicit light/dark switches clear MODE_STORAGE_KEY directly in the originating tab.
      if (readStorage(MODE_STORAGE_KEY) === 'auto') {
        notifyAll();
        return;
      }
      const signalled = normalizeResolved(event.newValue);
      signalledResolved = signalled;
      notifyAll();
    }
  };

  const onVisibility = () => {
    if (document.visibilityState === 'visible') {
      signalledResolved = null;
      notifyAll();
    }
  };

  const onFocus = () => {
    signalledResolved = null;
    notifyAll();
  };

  let mediaQueryList: MediaQueryList | null = null;
  const onMediaChange = () => {
    if (readStorage(MODE_STORAGE_KEY) === 'auto') {
      signalledResolved = null;
      const resolved = resolveFromPreference();
      isInternalSync = true;
      try {
        persistResolvedTheme(resolved);
      } finally {
        isInternalSync = false;
      }
      notifyAll();
    }
  };

  window.addEventListener('storage', onStorage);
  window.addEventListener('focus', onFocus);
  document.addEventListener('visibilitychange', onVisibility);
  try {
    if (typeof window.matchMedia === 'function') {
      mediaQueryList = window.matchMedia(MEDIA_QUERY);
      mediaQueryList.addEventListener('change', onMediaChange);
    }
  } catch {
    mediaQueryList = null;
  }

  return () => {
    unsubGlobal?.();
    window.removeEventListener('storage', onStorage);
    window.removeEventListener('focus', onFocus);
    document.removeEventListener('visibilitychange', onVisibility);
    mediaQueryList?.removeEventListener('change', onMediaChange);
  };
}

function subscribe(listener: () => void): () => void {
  if (listeners.size === 0 && typeof window !== 'undefined' && typeof document !== 'undefined') {
    detachExternalListeners = attachExternalListeners();
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && detachExternalListeners) {
      detachExternalListeners();
      detachExternalListeners = null;
      signalledResolved = null;
    }
  };
}

function applyThemeMode(next: AerialThemeMode): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  signalledResolved = null;
  const resolved = next === 'auto' ? resolveFromPreference() : next;
  if (next === 'auto') {
    writeStorage(MODE_STORAGE_KEY, 'auto');
  } else {
    removeStorage(MODE_STORAGE_KEY);
  }
  isInternalSync = true;
  try {
    persistResolvedTheme(resolved);
  } finally {
    isInternalSync = false;
  }
  applyDocumentTheme(resolved);
  for (const listener of [...listeners]) {
    listener();
  }
}

export function useAerialTheme(): UseAerialThemeResult {
  const snapshot = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
  const { mode, resolved } = parseSnapshot(snapshot);

  useEffect(() => {
    applyDocumentTheme(resolved);
  }, [resolved]);

  const setTheme = useCallback((next: AerialThemeMode) => {
    applyThemeMode(next);
  }, []);

  const toggleTheme = useCallback(() => {
    applyThemeMode(readState().resolved === 'dark' ? 'light' : 'dark');
  }, []);

  return {
    theme: mode,
    resolvedTheme: resolved,
    setTheme,
    toggleTheme,
  };
}
