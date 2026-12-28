import { IconButton } from '@aerial/ui';
import { useCallback, useEffect, useState } from 'react';

export type ThemeMode = 'dark' | 'light';

const COOKIE_NAME = 'theme';
const STORAGE_KEY = 'aerial-theme';
const MAX_AGE_SECONDS = 31_536_000;
const PROBE_COOKIE = '__aerial_theme_probe';
const THEME_COOKIE_RE = /(?:^|;\s*)theme=(dark|light)(?=;|\s|$)/;

const THEME_COLORS: Record<ThemeMode, string> = {
  dark: '#211c30',
  light: '#ebe5da',
};

const SUN_ICON = (
  <svg
    width="18"
    height="18"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
  </svg>
);

const MOON_ICON = (
  <svg
    width="18"
    height="18"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
  </svg>
);

function normalizeTheme(value: string | null | undefined): ThemeMode | null {
  return value === 'dark' || value === 'light' ? value : null;
}

export function parseThemeCookie(cookieString: string): ThemeMode | null {
  const match = THEME_COOKIE_RE.exec(cookieString);
  return normalizeTheme(match?.[1]);
}

function isIPAddress(hostname: string): boolean {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(hostname) || hostname.includes(':') || hostname.startsWith('[');
}

export function candidateCookieDomains(hostname: string): string[] {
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
  return window.location.protocol === 'https:';
}

export function probeCookieDomain(domain: string, secure: boolean): boolean {
  const tail = `; domain=${domain}; path=/; samesite=lax${secure ? '; secure' : ''}`;
  document.cookie = `${PROBE_COOKIE}=1; max-age=10${tail}`;
  const ok = new RegExp(`(?:^|;\\s*)${PROBE_COOKIE}=1(?:;|$)`).test(document.cookie);
  if (ok) {
    document.cookie = `${PROBE_COOKIE}=; max-age=0${tail}`;
  }
  return ok;
}

export function serializeThemeCookie(theme: ThemeMode, domain: string, secure: boolean): string {
  let cookie = `${COOKIE_NAME}=${theme}; path=/; max-age=${MAX_AGE_SECONDS}; samesite=lax`;
  if (domain) cookie += `; domain=${domain}`;
  if (secure) cookie += '; secure';
  return cookie;
}

export function resolveInitialTheme(): ThemeMode {
  const fromCookie = parseThemeCookie(document.cookie);
  if (fromCookie !== null) return fromCookie;
  try {
    const fromStore = normalizeTheme(window.localStorage.getItem(STORAGE_KEY));
    if (fromStore !== null) return fromStore;
  } catch {
    // Storage may be unavailable in restricted contexts.
  }
  const fromDom = normalizeTheme(document.documentElement.dataset.theme);
  if (fromDom !== null) return fromDom;
  if (typeof window.matchMedia === 'function' && !window.matchMedia('(prefers-color-scheme: dark)').matches) {
    return 'light';
  }
  return 'dark';
}

export function applyThemeToDocument(theme: ThemeMode): void {
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', THEME_COLORS[theme]);
  }
}

export function persistTheme(theme: ThemeMode): void {
  const secure = isSecureContext();
  const candidates = candidateCookieDomains(window.location.hostname);
  const domain = candidates.find((d) => probeCookieDomain(d, secure)) ?? '';
  document.cookie = serializeThemeCookie(theme, domain, secure);
  try {
    window.localStorage.setItem(STORAGE_KEY, theme);
  } catch {
    // Storage may be disabled or full; the cookie carries the choice.
  }
}

export function useTheme(): { theme: ThemeMode; toggleTheme: () => void } {
  const [theme, setTheme] = useState<ThemeMode>(resolveInitialTheme);

  useEffect(() => {
    applyThemeToDocument(theme);
  }, [theme]);

  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== STORAGE_KEY) return;
      const next = normalizeTheme(event.newValue);
      if (next !== null) setTheme(next);
    };
    window.addEventListener('storage', onStorage);
    return () => {
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  const toggleTheme = useCallback(() => {
    setTheme((prev) => {
      const next: ThemeMode = prev === 'dark' ? 'light' : 'dark';
      persistTheme(next);
      return next;
    });
  }, []);

  return { theme, toggleTheme };
}

export interface ThemeToggleProps {
  theme: ThemeMode;
  onToggle: () => void;
}

export function ThemeToggle({ theme, onToggle }: ThemeToggleProps) {
  return (
    <IconButton
      variant="secondary"
      size="sm"
      className="size-[34px] rounded-full border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink-muted shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-xl hover:border-accent/55 hover:text-ink"
      aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
      title="Toggle color theme"
      onClick={onToggle}
    >
      {theme === 'dark' ? SUN_ICON : MOON_ICON}
    </IconButton>
  );
}
