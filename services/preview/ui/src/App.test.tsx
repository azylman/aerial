import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import {
  candidateCookieDomains,
  parseThemeCookie,
  probeCookieDomain,
  resolveInitialTheme,
  serializeThemeCookie,
} from './theme';

function clearCookies() {
  document.cookie = 'theme=; path=/; max-age=0';
  document.cookie = '__aerial_theme_probe=; path=/; max-age=0';
}

describe('theme helpers', () => {
  beforeEach(() => {
    clearCookies();
    window.localStorage.clear();
    delete document.documentElement.dataset.theme;
    vi.stubGlobal('matchMedia', undefined);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('parses and serializes theme cookies', () => {
    expect(parseThemeCookie('foo=bar; theme=light; baz=1')).toBe('light');
    expect(parseThemeCookie('xtheme=light')).toBeNull();
    expect(parseThemeCookie('theme=neon')).toBeNull();
    expect(serializeThemeCookie('dark', '', false)).toBe('theme=dark; path=/; max-age=31536000; samesite=lax');
    expect(serializeThemeCookie('light', 'example.com', true)).toBe(
      'theme=light; path=/; max-age=31536000; samesite=lax; domain=example.com; secure',
    );
  });

  it('computes candidate cookie domains excluding localhost and IP addresses', () => {
    expect(candidateCookieDomains('localhost')).toEqual([]);
    expect(candidateCookieDomains('127.0.0.1')).toEqual([]);
    expect(candidateCookieDomains('[::1]')).toEqual([]);
    expect(candidateCookieDomains('')).toEqual([]);
    expect(candidateCookieDomains('preview.app.example.com.')).toEqual([
      'example.com',
      'app.example.com',
      'preview.app.example.com',
    ]);
  });

  it('resolves theme in cookie -> localStorage -> DOM -> matchMedia -> dark priority', () => {
    expect(resolveInitialTheme()).toBe('dark');

    vi.stubGlobal(
      'matchMedia',
      vi.fn().mockReturnValue({ matches: false }),
    );
    expect(resolveInitialTheme()).toBe('light');

    document.documentElement.dataset.theme = 'dark';
    expect(resolveInitialTheme()).toBe('dark');

    window.localStorage.setItem('aerial-theme', 'light');
    expect(resolveInitialTheme()).toBe('light');

    document.cookie = 'theme=dark; path=/';
    expect(resolveInitialTheme()).toBe('dark');
  });

  it('tolerates localStorage failures on resolve', () => {
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(resolveInitialTheme()).toBe('dark');
    getSpy.mockRestore();
  });

  it('probes cookie domains and cleans up accepted probe cookies', () => {
    // Rejected domain on localhost returns false.
    expect(probeCookieDomain('example.com', false)).toBe(false);
    expect(probeCookieDomain('example.com', true)).toBe(false);

    // Accepted probe cookie is cleared immediately.
    let jar = '';
    const desc = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie');
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      get: () => jar,
      set: (value: string) => {
        if (value.includes('max-age=0')) {
          jar = '';
        } else {
          jar = value.split(';')[0] ?? '';
        }
      },
    });
    try {
      expect(probeCookieDomain('example.com', false)).toBe(true);
      expect(jar).toBe('');
    } finally {
      if (desc) {
        Object.defineProperty(document, 'cookie', desc);
      }
    }
  });
});

describe('App routing and theme toggle', () => {
  beforeEach(() => {
    clearCookies();
    window.localStorage.clear();
    delete document.documentElement.dataset.theme;
    window.history.replaceState({}, '', '/preview/');
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: true }));
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders IndexView on /preview/ and syncs theme toggle to cookie, localStorage, and DOM', async () => {
    const meta = document.createElement('meta');
    meta.name = 'theme-color';
    meta.content = '#171324';
    document.head.appendChild(meta);

    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ has_storybook: false, items: [] }), { status: 200 })),
    );

    render(<App />);
    expect(screen.getByRole('heading', { name: 'Previews' })).toBeTruthy();

    await waitFor(() => {
      expect(screen.getByText('No active previews')).toBeTruthy();
    });

    const toggle = screen.getByRole('button', { name: 'Switch to light theme' });
    fireEvent.click(toggle);

    expect(document.documentElement.dataset.theme).toBe('light');
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(document.cookie).toContain('theme=light');
    expect(meta.getAttribute('content')).toBe('#ebe5da');

    // Cross-tab storage event updates theme reactively.
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', { key: 'other', newValue: 'light' }));
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: 'invalid' }));
      window.dispatchEvent(new StorageEvent('storage', { key: 'aerial-theme', newValue: 'dark' }));
    });
    expect(document.documentElement.dataset.theme).toBe('dark');

    // Tolerates localStorage write failures when toggling.
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('quota');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Switch to light theme' }));
    expect(document.cookie).toContain('theme=light');

    meta.remove();
  });

  it('renders ShellView on /preview/{slug}/', async () => {
    window.history.replaceState({}, '', '/preview/demo/');
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            slug: 'demo',
            title: 'Demo Shell',
            app_url: '/preview/demo/app/',
            pick_url: '/preview/demo/pick',
            events_url: '/preview/demo/events',
            created_at: '2026-12-27T12:00:00Z',
            expires_at: '2026-12-29T12:00:00Z',
          }),
          { status: 200 },
        ),
      ),
    );

    render(<App />);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Demo Shell' })).toBeTruthy();
    });
  });
});
