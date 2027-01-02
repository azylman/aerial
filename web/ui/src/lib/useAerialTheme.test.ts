import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useAerialTheme } from './useAerialTheme';

type MediaChangeListener = () => void;

function createMockMatchMedia(initialDark: boolean) {
  let matches = initialDark;
  const listeners = new Set<MediaChangeListener>();

  const mql = {
    get matches() {
      return matches;
    },
    media: '(prefers-color-scheme: dark)',
    onchange: null,
    addEventListener: vi.fn((_event: string, listener: MediaChangeListener) => {
      listeners.add(listener);
    }),
    removeEventListener: vi.fn((_event: string, listener: MediaChangeListener) => {
      listeners.delete(listener);
    }),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
  } as unknown as MediaQueryList;

  const matchMedia = vi.fn(() => mql);
  Object.defineProperty(window, 'matchMedia', {
    value: matchMedia,
    configurable: true,
    writable: true,
  });

  return {
    matchMedia,
    mql,
    setDark(next: boolean) {
      matches = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

function createCookieJar(acceptDomain?: (domain: string) => boolean) {
  const store = new Map<string, string>();
  const rawWrites: string[] = [];

  const cookieDesc = {
    configurable: true,
    get() {
      return [...store.entries()].map(([key, value]) => `${key}=${value}`).join('; ');
    },
    set(raw: string) {
      rawWrites.push(raw);
      const parts = raw.split(';').map((part) => part.trim());
      const [pair = ''] = parts;
      const eq = pair.indexOf('=');
      if (eq === -1) return;
      const name = pair.slice(0, eq);
      const value = pair.slice(eq + 1);
      const domainPart = parts.find((p) => p.toLowerCase().startsWith('domain='));
      const domain = domainPart ? domainPart.slice(7) : '';
      if (domain && acceptDomain && !acceptDomain(domain)) {
        return;
      }
      const maxAgePart = parts.find((p) => p.toLowerCase().startsWith('max-age='));
      const maxAge = maxAgePart ? Number(maxAgePart.slice(8)) : NaN;
      if (maxAge === 0) {
        store.delete(name);
      } else {
        store.set(name, value);
      }
    },
  };

  Object.defineProperty(document, 'cookie', cookieDesc);
  return { store, rawWrites };
}

function clearThemeCookieAndStorage() {
  document.cookie = 'theme=; path=/; max-age=0';
  window.localStorage.clear();
  delete document.documentElement.dataset.theme;
  document.documentElement.style.colorScheme = '';
  document.querySelectorAll('meta[name="theme-color"]').forEach((el) => el.remove());
  Reflect.deleteProperty(window, 'AerialTheme');
}

describe('useAerialTheme', () => {
  const originalLocation = window.location;
  const originalCookieDescriptor = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie');
  const originalMatchMediaDescriptor = Object.getOwnPropertyDescriptor(window, 'matchMedia');

  beforeEach(() => {
    clearThemeCookieAndStorage();
    const meta = document.createElement('meta');
    meta.name = 'theme-color';
    meta.content = '';
    document.head.appendChild(meta);
    createMockMatchMedia(true);
  });

  afterEach(() => {
    cleanup();
    if (originalCookieDescriptor) {
      Object.defineProperty(document, 'cookie', originalCookieDescriptor);
    }
    vi.restoreAllMocks();
    clearThemeCookieAndStorage();
    if (window.location !== originalLocation) {
      Object.defineProperty(window, 'location', {
        value: originalLocation,
        configurable: true,
        writable: true,
      });
    }
    if (originalMatchMediaDescriptor) {
      Object.defineProperty(window, 'matchMedia', originalMatchMediaDescriptor);
    }
  });

  it('creates and updates a single theme-color meta tag when absent from HTML', () => {
    document.querySelectorAll('meta[name="theme-color"]').forEach((el) => el.remove());
    expect(document.querySelectorAll('meta[name="theme-color"]')).toHaveLength(0);

    const { result } = renderHook(() => useAerialTheme());
    let metas = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]');
    expect(metas).toHaveLength(1);
    expect(metas[0]?.content).toBe('#181825');

    act(() => {
      result.current.setTheme('light');
    });
    metas = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]');
    expect(metas).toHaveLength(1);
    expect(metas[0]?.content).toBe('#eff1f5');

    act(() => {
      result.current.setTheme('dark');
    });
    metas = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]');
    expect(metas).toHaveLength(1);
    expect(metas[0]?.content).toBe('#181825');
  });

  it('defaults to dark and updates theme-color meta', () => {
    const { result } = renderHook(() => useAerialTheme());
    expect(result.current.theme).toBe('dark');
    expect(result.current.resolvedTheme).toBe('dark');
    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(document.documentElement.style.colorScheme).toBe('dark');
    expect(document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')?.content).toBe(
      '#181825',
    );
  });

  it('respects theme cookie first, then localStorage, then prefers-color-scheme', () => {
    createMockMatchMedia(false);
    const { result, unmount } = renderHook(() => useAerialTheme());
    expect(result.current.resolvedTheme).toBe('light');
    unmount();

    window.localStorage.setItem('aerial-theme', 'dark');
    const fromStorage = renderHook(() => useAerialTheme());
    expect(fromStorage.result.current.resolvedTheme).toBe('dark');
    fromStorage.unmount();

    document.cookie = 'xtheme=dark; path=/';
    document.cookie = 'theme=light; path=/';
    const fromCookie = renderHook(() => useAerialTheme());
    expect(fromCookie.result.current.resolvedTheme).toBe('light');
  });

  it('toggles theme, writes cookie/localStorage, and updates meta theme-color', () => {
    const jar = createCookieJar();
    const { result } = renderHook(() => useAerialTheme());

    act(() => {
      result.current.toggleTheme();
    });
    expect(result.current.theme).toBe('light');
    expect(result.current.resolvedTheme).toBe('light');
    expect(jar.store.get('theme')).toBe('light');
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(document.documentElement.style.colorScheme).toBe('light');
    expect(document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')?.content).toBe(
      '#eff1f5',
    );

    // Calling setTheme with the same value still succeeds without duplicate cookie churn.
    const writesBefore = jar.rawWrites.length;
    act(() => {
      result.current.setTheme('light');
    });
    expect(jar.rawWrites.length).toBe(writesBefore);

    act(() => {
      result.current.toggleTheme();
    });
    expect(result.current.resolvedTheme).toBe('dark');
    expect(jar.store.get('theme')).toBe('dark');
  });

  it('probes parent cookie domains and repairs duplicate theme cookies', () => {
    const jar = createCookieJar((domain) => domain === 'example.com');
    Object.defineProperty(window, 'location', {
      value: {
        ...originalLocation,
        hostname: 'app.sub.example.com.',
        protocol: 'https:',
      },
      configurable: true,
      writable: true,
    });

    const { result } = renderHook(() => useAerialTheme());
    act(() => {
      result.current.setTheme('light');
    });
    expect(jar.rawWrites.some((w) => w.includes('domain=example.com') && w.includes('; secure'))).toBe(
      true,
    );

    // Second write reuses cached domain for the same hostname without re-probing.
    const writesBeforeCached = jar.rawWrites.length;
    act(() => {
      result.current.setTheme('dark');
    });
    expect(jar.store.get('theme')).toBe('dark');
    expect(
      jar.rawWrites.slice(writesBeforeCached).some((w) => w.includes('__aerial_theme_probe')),
    ).toBe(false);

    // IP and localhost hostnames skip domain probing.
    const ipJar = createCookieJar(() => true);
    Object.defineProperty(window, 'location', {
      value: {
        ...originalLocation,
        hostname: '127.0.0.1',
        protocol: 'http:',
      },
      configurable: true,
      writable: true,
    });
    act(() => {
      result.current.setTheme('light');
    });
    expect(ipJar.rawWrites.some((w) => w.includes('__aerial_theme_probe'))).toBe(false);
    expect(ipJar.rawWrites.some((w) => w.includes('domain='))).toBe(false);

    const writesBeforeLocalhost = ipJar.rawWrites.length;
    Object.defineProperty(window, 'location', {
      value: {
        ...originalLocation,
        hostname: 'localhost',
        protocol: 'http:',
      },
      configurable: true,
      writable: true,
    });
    act(() => {
      result.current.setTheme('dark');
    });
    expect(
      ipJar.rawWrites.slice(writesBeforeLocalhost).some((w) => w.includes('__aerial_theme_probe')),
    ).toBe(false);
    expect(ipJar.rawWrites.slice(writesBeforeLocalhost).some((w) => w.includes('domain='))).toBe(
      false,
    );

    // Empty cookie list and duplicate theme cookies trigger cleanup path.
    let duplicateCookie = 'theme=dark; other=1; theme=light';
    const dupWrites: string[] = [];
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      get: () => duplicateCookie,
      set: (raw: string) => {
        dupWrites.push(raw);
        if (raw.startsWith('theme=;')) {
          duplicateCookie = 'theme=light';
        } else if (raw.startsWith('theme=')) {
          duplicateCookie = raw.split(';')[0] ?? '';
        }
      },
    });
    act(() => {
      result.current.setTheme('dark');
    });
    expect(dupWrites.some((w) => w.startsWith('theme=; path=/; max-age=0'))).toBe(true);
  });

  it('handles auto mode and tracks prefers-color-scheme changes', () => {
    const media = createMockMatchMedia(true);
    const { result } = renderHook(() => useAerialTheme());

    act(() => {
      result.current.setTheme('auto');
    });
    expect(result.current.theme).toBe('auto');
    expect(result.current.resolvedTheme).toBe('dark');
    expect(window.localStorage.getItem('aerial-theme-mode')).toBe('auto');

    act(() => {
      media.setDark(false);
    });
    expect(result.current.theme).toBe('auto');
    expect(result.current.resolvedTheme).toBe('light');
    expect(document.documentElement.dataset.theme).toBe('light');

    // Explicit toggle exits auto mode.
    act(() => {
      result.current.toggleTheme();
    });
    expect(result.current.theme).toBe('dark');
    expect(result.current.resolvedTheme).toBe('dark');
    expect(window.localStorage.getItem('aerial-theme-mode')).toBeNull();

    // Media changes do nothing when not in auto mode.
    act(() => {
      media.setDark(false);
    });
    expect(result.current.resolvedTheme).toBe('dark');
  });

  it('syncs with window.AerialTheme when present', () => {
    let externalTheme: 'dark' | 'light' = 'light';
    const externalListeners = new Set<(theme: 'dark' | 'light') => void>();
    const aerialThemeMock = {
      get: vi.fn(() => externalTheme),
      set: vi.fn((next: 'dark' | 'light') => {
        externalTheme = next;
        for (const fn of [...externalListeners]) fn(next);
      }),
      subscribe: vi.fn((fn: (theme: 'dark' | 'light') => void) => {
        externalListeners.add(fn);
        return () => {
          externalListeners.delete(fn);
        };
      }),
    };
    Object.defineProperty(window, 'AerialTheme', {
      value: aerialThemeMock,
      configurable: true,
      writable: true,
    });

    const { result, unmount } = renderHook(() => useAerialTheme());
    expect(result.current.resolvedTheme).toBe('light');

    // Persisting delegates to window.AerialTheme.set without directly mutating localStorage.
    act(() => {
      result.current.setTheme('dark');
    });
    expect(aerialThemeMock.set).toHaveBeenCalledWith('dark');
    expect(window.localStorage.getItem('aerial-theme')).toBeNull();

    // Setting auto calls AerialTheme.set with internal sync guard so auto mode stays active.
    aerialThemeMock.set.mockClear();
    act(() => {
      result.current.setTheme('auto');
    });
    expect(result.current.theme).toBe('auto');
    expect(aerialThemeMock.set).toHaveBeenCalledTimes(1);
    expect(aerialThemeMock.set).toHaveBeenCalledWith('dark');

    // External opposite-theme update clears auto mode.
    act(() => {
      externalTheme = 'light';
      for (const fn of [...externalListeners]) fn('light');
    });
    expect(result.current.theme).toBe('light');
    expect(result.current.resolvedTheme).toBe('light');

    // Setting auto again and receiving a matching OS-theme update preserves auto mode.
    act(() => {
      result.current.setTheme('auto');
    });
    act(() => {
      externalTheme = 'dark';
      for (const fn of [...externalListeners]) fn('dark');
    });
    expect(result.current.theme).toBe('auto');

    unmount();
    expect(externalListeners.size).toBe(0);
  });

  it('preserves auto mode on aerial-theme storage events and honors signalled value over stale cookie', () => {
    createMockMatchMedia(true);
    document.cookie = 'theme=dark; path=/';
    window.localStorage.setItem('aerial-theme-mode', 'auto');
    const { result } = renderHook(() => useAerialTheme());
    expect(result.current.theme).toBe('auto');

    // Another tab writing the resolved value during auto must not wipe aerial-theme-mode.
    act(() => {
      window.localStorage.setItem('aerial-theme', 'light');
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: 'light' }));
    });
    expect(window.localStorage.getItem('aerial-theme-mode')).toBe('auto');
    expect(result.current.theme).toBe('auto');

    // Explicit switch removes aerial-theme-mode, and storage signal overrides a stale cookie.
    act(() => {
      window.localStorage.removeItem('aerial-theme-mode');
      window.dispatchEvent(
        new StorageEvent('storage', { key: 'aerial-theme-mode', newValue: null }),
      );
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: 'light' }));
    });
    expect(result.current.theme).toBe('light');
    expect(result.current.resolvedTheme).toBe('light');
    expect(document.documentElement.dataset.theme).toBe('light');

    // Focus clears the transient signal and re-reads the canonical cookie.
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(result.current.resolvedTheme).toBe('dark');
    expect(document.documentElement.dataset.theme).toBe('dark');
  });

  it('handles storage, focus, visibilitychange, and multiple subscribers cleanly', () => {
    const first = renderHook(() => useAerialTheme());
    const second = renderHook(() => useAerialTheme());

    act(() => {
      window.localStorage.setItem('aerial-theme-mode', 'auto');
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme-mode', newValue: 'auto' }));
    });
    expect(first.result.current.theme).toBe('auto');
    expect(second.result.current.theme).toBe('auto');

    act(() => {
      window.localStorage.removeItem('aerial-theme-mode');
      window.dispatchEvent(
        new StorageEvent('storage', { key: 'aerial-theme-mode', newValue: null }),
      );
      window.localStorage.setItem('aerial-theme', 'light');
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: 'light' }));
    });
    expect(first.result.current.theme).toBe('light');
    expect(second.result.current.resolvedTheme).toBe('light');

    act(() => {
      window.localStorage.removeItem('aerial-theme');
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: null }));
    });
    expect(first.result.current.resolvedTheme).toBe('dark');

    act(() => {
      document.cookie = 'theme=light; path=/';
      window.dispatchEvent(new Event('focus'));
    });
    expect(first.result.current.resolvedTheme).toBe('light');

    act(() => {
      document.cookie = 'theme=dark; path=/';
      Object.defineProperty(document, 'visibilityState', {
        value: 'hidden',
        configurable: true,
      });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(first.result.current.resolvedTheme).toBe('light');

    act(() => {
      Object.defineProperty(document, 'visibilityState', {
        value: 'visible',
        configurable: true,
      });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(first.result.current.resolvedTheme).toBe('dark');

    first.unmount();
    second.unmount();
  });

  it('handles missing matchMedia, missing meta tag, and throwing storage/cookies gracefully', () => {
    document.querySelectorAll('meta[name="theme-color"]').forEach((el) => el.remove());
    Object.defineProperty(window, 'matchMedia', {
      value: () => {
        throw new Error('matchMedia unavailable');
      },
      configurable: true,
      writable: true,
    });
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      get() {
        throw new Error('cookies blocked');
      },
      set() {
        throw new Error('cookies blocked');
      },
    });

    const { result } = renderHook(() => useAerialTheme());
    expect(result.current.resolvedTheme).toBe('dark');
    act(() => {
      result.current.setTheme('light');
    });
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('falls back gracefully when cookie probe throws and matchMedia is undefined', () => {
    Object.defineProperty(window, 'matchMedia', {
      value: undefined,
      configurable: true,
      writable: true,
    });
    Object.defineProperty(window, 'location', {
      value: {
        ...originalLocation,
        hostname: 'app.example.com',
        protocol: 'http:',
      },
      configurable: true,
      writable: true,
    });
    let cookieThrows = true;
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      get: () => {
        if (cookieThrows) throw new Error('blocked');
        return '';
      },
      set: () => {
        if (cookieThrows) throw new Error('blocked');
      },
    });

    const { result } = renderHook(() => useAerialTheme());
    act(() => {
      result.current.setTheme('light');
    });
    expect(result.current.resolvedTheme).toBe('light');

    cookieThrows = false;
    act(() => {
      result.current.setTheme('auto');
    });
    expect(result.current.theme).toBe('auto');
  });

  it('handles duplicate cookie cleanup when cookie deletion throws', () => {
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      get: () => 'theme=dark; theme=light',
      set: () => {
        throw new Error('read-only cookie');
      },
    });

    const { result } = renderHook(() => useAerialTheme());
    act(() => {
      result.current.setTheme('light');
    });
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('clears opposing theme classes on html and updates all theme-color meta tags', () => {
    const lightMeta = document.createElement('meta');
    lightMeta.name = 'theme-color';
    lightMeta.media = '(prefers-color-scheme: light)';
    lightMeta.content = '';
    document.head.appendChild(lightMeta);
    document.documentElement.classList.add('dark');

    const { result } = renderHook(() => useAerialTheme());
    act(() => {
      result.current.setTheme('light');
    });
    expect(document.documentElement.classList.contains('dark')).toBe(false);
    const metas = [...document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')];
    expect(metas.length).toBeGreaterThanOrEqual(2);
    expect(metas.every((meta) => meta.content === '#eff1f5')).toBe(true);

    document.documentElement.classList.add('light');
    act(() => {
      result.current.setTheme('dark');
    });
    expect(document.documentElement.classList.contains('light')).toBe(false);
    expect(metas.every((meta) => meta.content === '#181825')).toBe(true);
  });
});
