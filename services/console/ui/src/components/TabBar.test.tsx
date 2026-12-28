import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useConsoleStore } from '../store/store';
import { formatCompactBadge, TabBar, TABS, tabButtonId } from './TabBar';

describe('formatCompactBadge', () => {
  it.each([
    { count: 0, want: '0' },
    { count: 42, want: '42' },
    { count: 999, want: '999' },
    { count: 1000, want: '1k' },
    { count: 1250, want: '1.3k' },
    { count: 27842, want: '27.8k' },
    { count: 28000, want: '28k' },
    { count: 120500, want: '121k' },
    { count: 1000000, want: '1m' },
    { count: 1500000, want: '1.5m' },
    { count: 125000000, want: '125m' },
  ])('$count -> $want', ({ count, want }) => {
    expect(formatCompactBadge(count)).toBe(want);
  });
});

describe('TabBar', () => {
  beforeEach(() => {
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  });
  afterEach(() => {
    cleanup();
    Object.defineProperty(window, 'scrollY', { value: 0, configurable: true });
  });

  it('renders strictly 6 Console tabs with no Home/startpage tab', () => {
    expect(TABS.map((t) => t.id)).toEqual(['telemetry', 'tasks', 'schedules', 'memory', 'builds', 'docket']);
    render(<TabBar />);
    const tabs = screen.getAllByRole('tab');
    expect(tabs).toHaveLength(6);
    expect(screen.queryByRole('tab', { name: /Home/ })).toBeNull();
    expect(screen.getByRole('tablist', { name: 'Command Center Views' })).toBeTruthy();
  });

  it('renders full counts on desktop and compact counts with unique IDs on mobile', () => {
    useConsoleStore.getState().setFactsCount(27842);
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);

    render(
      <>
        <TabBar />
        <TabBar mobile />
      </>,
    );

    const desktopMem = document.getElementById(tabButtonId('memory'));
    const mobileMem = document.getElementById(tabButtonId('memory', true));
    expect(desktopMem).not.toBeNull();
    expect(mobileMem).not.toBeNull();
    expect(desktopMem?.id).not.toBe(mobileMem?.id);
    expect(desktopMem?.querySelector('.tab-badge')?.textContent).toBe('27842');
    expect(mobileMem?.querySelector('.tab-badge')?.textContent).toBe('27.8k');
    expect(mobileMem?.querySelector('.tab-badge')?.getAttribute('title')).toBe('27842');

    const mobileList = screen.getByRole('tablist', { name: 'Command Center Views (Mobile)' });
    expect(mobileList.className).toContain('fixed');
    expect(mobileList.className).toContain('bottom-0');
    expect(mobileList.className).toContain('grid-cols-6');
    expect(mobileList.className).toContain('md:hidden');

    Object.defineProperty(window, 'scrollY', { value: 180, configurable: true });
    act(() => mobileMem?.click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('memory');
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, left: 0, behavior: 'instant' });
  });
});
