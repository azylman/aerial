import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ClusterResponse } from '../api/types';
import { useConsoleStore } from '../store/store';
import { formatCompactBadge, TabBar, tabButtonId } from './TabBar';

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

    Object.defineProperty(window, 'scrollY', { value: 180, configurable: true });
    act(() => mobileMem?.click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('memory');
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, left: 0, behavior: 'instant' });
  });

  it('renders vertical desktop navigation with orientation="vertical" and collapsed icon tooltips', () => {
    useConsoleStore.getState().setFactsCount(42);
    const cluster: ClusterResponse = {
      system_time: '2026-11-08T12:00:00Z',
      cluster_status: 'healthy',
      active_tasks_count: 0,
      active_tasks: [],
      services: [],
      deployments: [],
      ongoing_deploy: '',
      is_deploying: false,
    };
    useConsoleStore.getState().setCluster(cluster);

    const { rerender } = render(<TabBar />);
    const nav = document.getElementById('command-rail-nav');
    expect(nav?.getAttribute('aria-orientation')).toBe('vertical');

    const overviewExpanded = document.getElementById(tabButtonId('telemetry'));
    const memoryExpanded = document.getElementById(tabButtonId('memory'));
    expect(overviewExpanded?.getAttribute('title')).toBeNull();
    expect(memoryExpanded?.querySelector('.tab-badge')?.classList.contains('sr-only')).toBe(false);
    expect(memoryExpanded?.querySelector('.tab-badge-dot')).toBeNull();

    rerender(<TabBar collapsed />);
    const overviewCollapsed = document.getElementById(tabButtonId('telemetry'));
    const memoryCollapsed = document.getElementById(tabButtonId('memory'));
    const tasksCollapsed = document.getElementById(tabButtonId('tasks'));
    expect(overviewCollapsed?.getAttribute('title')).toBe('Overview');
    expect(memoryCollapsed?.getAttribute('title')).toBe('Memory (42)');
    expect(tasksCollapsed?.getAttribute('title')).toBe('Tasks (0)');
    expect(memoryCollapsed?.querySelector('span:nth-child(2)')?.classList.contains('sr-only')).toBe(true);
    expect(memoryCollapsed?.querySelector('.tab-badge')?.classList.contains('sr-only')).toBe(true);
    expect(memoryCollapsed?.querySelector('.tab-badge-dot')).not.toBeNull();
    expect(tasksCollapsed?.querySelector('.tab-badge-dot')).toBeNull();
    expect(overviewCollapsed?.querySelector('.tab-badge-dot')).toBeNull();
  });

  it('supports keyboard arrow, Home, and End navigation on desktop and mobile', async () => {
    const pressKey = async (el: Element, key: string) => {
      await act(async () => {
        fireEvent.keyDown(el, { key });
        await Promise.resolve();
      });
    };

    const { rerender } = render(<TabBar />);
    const overviewTab = document.getElementById(tabButtonId('telemetry'))!;
    overviewTab.focus();

    await pressKey(overviewTab, 'Enter');
    expect(useConsoleStore.getState().ui.activeTab).toBe('telemetry');

    await pressKey(overviewTab, 'ArrowDown');
    expect(useConsoleStore.getState().ui.activeTab).toBe('tasks');
    expect(document.activeElement?.id).toBe(tabButtonId('tasks'));
    await pressKey(document.activeElement!, 'ArrowUp');
    expect(useConsoleStore.getState().ui.activeTab).toBe('telemetry');
    expect(document.activeElement?.id).toBe(tabButtonId('telemetry'));
    await pressKey(document.activeElement!, 'End');
    expect(useConsoleStore.getState().ui.activeTab).toBe('docket');
    expect(document.activeElement?.id).toBe(tabButtonId('docket'));
    await pressKey(document.activeElement!, 'Home');
    expect(useConsoleStore.getState().ui.activeTab).toBe('telemetry');
    expect(document.activeElement?.id).toBe(tabButtonId('telemetry'));

    rerender(<TabBar mobile />);
    const mobileOverview = document.getElementById(tabButtonId('telemetry', true))!;
    mobileOverview.focus();
    await pressKey(mobileOverview, 'ArrowRight');
    expect(useConsoleStore.getState().ui.activeTab).toBe('tasks');
    expect(document.activeElement?.id).toBe(tabButtonId('tasks', true));
    await pressKey(document.activeElement!, 'ArrowLeft');
    expect(useConsoleStore.getState().ui.activeTab).toBe('telemetry');
    expect(document.activeElement?.id).toBe(tabButtonId('telemetry', true));
  });

  it('derives arrow navigation from the focused button and maintains roving tabindex', async () => {
    const pressKey = async (el: Element, key: string) => {
      await act(async () => {
        fireEvent.keyDown(el, { key });
        await Promise.resolve();
      });
    };

    render(<TabBar />);
    const overviewBtn = document.getElementById(tabButtonId('telemetry'))!;
    const buildsBtn = document.getElementById(tabButtonId('builds'))!;
    expect(overviewBtn.tabIndex).toBe(0);
    expect(buildsBtn.tabIndex).toBe(-1);

    // Focus a non-active button; ArrowDown must advance from Builds -> Docket, not Overview -> Tasks.
    buildsBtn.focus();
    await pressKey(buildsBtn, 'ArrowDown');
    expect(useConsoleStore.getState().ui.activeTab).toBe('docket');
    expect(document.activeElement?.id).toBe(tabButtonId('docket'));
    expect(overviewBtn.tabIndex).toBe(-1);
    expect(document.getElementById(tabButtonId('docket'))?.tabIndex).toBe(0);

    // Focus a non-active button again; ArrowUp must step from Builds -> Memory.
    buildsBtn.focus();
    await pressKey(buildsBtn, 'ArrowUp');
    expect(useConsoleStore.getState().ui.activeTab).toBe('memory');
    expect(document.activeElement?.id).toBe(tabButtonId('memory'));
    expect(document.getElementById(tabButtonId('memory'))?.tabIndex).toBe(0);

    // Events originating from the nav container itself fall back to activeTab (Memory -> Builds).
    const nav = document.getElementById('command-rail-nav')!;
    await pressKey(nav, 'ArrowDown');
    expect(useConsoleStore.getState().ui.activeTab).toBe('builds');
    expect(document.activeElement?.id).toBe(tabButtonId('builds'));
  });
});
