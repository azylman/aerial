import { fireEvent, screen, waitFor } from '@testing-library/react';
import { composeStories } from '@storybook/react-vite';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import preview from '../.storybook/preview';
import * as siteStories from './App.stories';

const { Changelog, Comparison, Docs, Landing, SearchModal } = composeStories(siteStories, preview);

describe('App.stories', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}`);
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
  });

  afterEach(() => {
    window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}`);
    document.cookie = 'theme=; path=/; max-age=0';
    window.localStorage.clear();
    vi.restoreAllMocks();
  });

  it('renders the Docs view on initial mount and after switching from Landing', async () => {
    await Docs.run();
    expect(window.location.hash).toBe('#/docs');
    expect(screen.getByTestId('handbook-view')).toBeTruthy();

    await Landing.run();
    expect(window.location.hash).toBe('');
    expect(screen.getByTestId('landing-view')).toBeTruthy();

    await Docs.run();
    expect(window.location.hash).toBe('#/docs');
    expect(screen.getByTestId('handbook-view')).toBeTruthy();
  });

  it('renders the Changelog view', async () => {
    await Changelog.run();
    expect(window.location.hash).toBe('#/changelog');
    expect(screen.getByTestId('changelog-view')).toBeTruthy();
  });

  it('activates the requested landing section hash', async () => {
    await Comparison.run();
    expect(window.location.hash).toBe('#comparison');
    expect(screen.getByTestId('landing-view')).toBeTruthy();
    expect(screen.getByTestId('nav-link-comparison').getAttribute('aria-current')).toBe('location');
  });

  it('opens the handbook search modal on the SearchModal story', async () => {
    await SearchModal.run();
    expect(window.location.hash).toBe('');
    expect(screen.getByTestId('handbook-search-dialog')).toBeTruthy();
  });

  it('keeps the theme cookie and aerial-theme key untouched while syncing toolbar and toggle', async () => {
    document.cookie = 'theme=light; path=/';
    window.localStorage.setItem('aerial-theme', 'light');
    window.localStorage.setItem('aerial-site-theme', 'light');

    await Landing.run({ globals: { theme: 'dark' } });
    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(document.documentElement.classList.contains('light')).toBe(false);
    expect(document.cookie).toContain('theme=light');
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(window.localStorage.getItem('aerial-site-theme')).toBe('light');

    const toLightBtn = screen.getByRole('button', { name: 'Switch to light theme' });
    fireEvent.click(toLightBtn);

    expect(document.documentElement.dataset.theme).toBe('light');
    expect(document.documentElement.classList.contains('light')).toBe(true);
    expect(document.documentElement.classList.contains('dark')).toBe(false);
    const toDarkBtn = screen.getByRole('button', { name: 'Switch to dark theme' });
    fireEvent.click(toDarkBtn);

    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(document.documentElement.classList.contains('light')).toBe(false);
    expect(screen.getByRole('button', { name: 'Switch to light theme' })).toBeTruthy();
    expect(document.cookie).toContain('theme=light');
    expect(window.localStorage.getItem('aerial-site-theme')).toBe('light');
    // @aerial/ui useAerialTheme mirrors the toggled theme to localStorage['aerial-theme']
    // even when Storybook's window.AerialTheme shim keeps the shared cookie untouched.
    expect(window.localStorage.getItem('aerial-theme')).toBe('dark');
  });

  it('keeps side-by-side panes isolated when toggling theme inside a pane', async () => {
    document.cookie = 'theme=light; path=/';
    window.localStorage.setItem('aerial-theme', 'light');

    await Landing.run({ globals: { theme: 'both' } });
    expect(document.documentElement.hasAttribute('data-theme')).toBe(false);
    expect(document.documentElement.classList.contains('dark')).toBe(false);
    expect(document.documentElement.classList.contains('light')).toBe(false);

    const panes = Array.from(document.querySelectorAll('section[data-theme]'));
    expect(panes.map((el) => el.getAttribute('data-theme'))).toEqual(['dark', 'light']);

    const toggleButtons = screen.getAllByRole('button', { name: /Switch to (dark|light) theme/ });
    fireEvent.click(toggleButtons[0]!);

    await waitFor(() => {
      expect(document.documentElement.hasAttribute('data-theme')).toBe(false);
      expect(document.documentElement.classList.contains('dark')).toBe(false);
      expect(document.documentElement.classList.contains('light')).toBe(false);
    });
    expect(panes.map((el) => el.getAttribute('data-theme'))).toEqual(['dark', 'light']);
    expect(document.cookie).toContain('theme=light');
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
  });
});
