import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

function clearCookies() {
  document.cookie = 'theme=; path=/; max-age=0';
  document.cookie = '__aerial_theme_probe=; path=/; max-age=0';
}

describe('App routing and theme toggle', () => {
  beforeEach(() => {
    clearCookies();
    window.localStorage.clear();
    delete document.documentElement.dataset.theme;
    window.history.replaceState({}, '', '/preview/');
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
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
