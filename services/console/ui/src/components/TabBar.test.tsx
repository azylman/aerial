import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ClusterResponse } from '../api/types';
import { useConsoleStore } from '../store/store';
import { formatCompactBadge, TabBar, tabButtonId, tabPanelId } from './TabBar';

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
    expect(desktopMem?.getAttribute('aria-controls')).toBe(tabPanelId('memory'));
    expect(mobileMem?.getAttribute('aria-controls')).toBe(tabPanelId('memory'));
    expect(mobileMem?.style.minHeight).toBe('44px');
    expect(screen.getByRole('tablist', { name: 'Command Center Views (Mobile)' }).style.height).toBe('auto');
    expect(desktopMem?.querySelector('[data-tone]')?.textContent).toBe('27842');
    expect(mobileMem?.querySelector('[data-tone]')?.textContent).toBe('27.8k');
    expect(mobileMem?.querySelector('[data-tone]')?.getAttribute('title')).toBe('27842');

    Object.defineProperty(window, 'scrollY', { value: 180, configurable: true });
    act(() => fireEvent.click(mobileMem!));
    expect(useConsoleStore.getState().ui.activeTab).toBe('memory');
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, left: 0, behavior: 'instant' });
  });

  it('renders vertical desktop tablist with orientation="vertical" and collapsed icon tooltips', async () => {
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
    const tablist = screen.getByRole('tablist', { name: 'Command Center Views' });
    expect(tablist.id).toBe('command-rail-nav');
    expect(tablist.getAttribute('aria-orientation')).toBe('vertical');

    const overviewExpanded = document.getElementById(tabButtonId('telemetry'));
    const memoryExpanded = document.getElementById(tabButtonId('memory'));
    expect(overviewExpanded?.getAttribute('title')).toBeNull();
    expect(overviewExpanded?.getAttribute('aria-controls')).toBe(tabPanelId('telemetry'));
    expect(memoryExpanded?.querySelector('[data-tone]')?.classList.contains('sr-only')).toBe(false);
    expect(memoryExpanded?.querySelector('[aria-hidden="true"][data-tone="accent"]')).toBeNull();

    rerender(<TabBar collapsed />);
    const overviewCollapsed = document.getElementById(tabButtonId('telemetry'))!;
    const memoryCollapsed = document.getElementById(tabButtonId('memory'))!;
    const tasksCollapsed = document.getElementById(tabButtonId('tasks'))!;
    expect(overviewCollapsed.getAttribute('title')).toBeNull();
    expect(memoryCollapsed.getAttribute('title')).toBeNull();
    expect(tasksCollapsed.getAttribute('title')).toBeNull();
    expect(memoryCollapsed.querySelector('span')?.classList.contains('sr-only')).toBe(true);
    expect(memoryCollapsed.querySelector('[data-tone]')?.classList.contains('sr-only')).toBe(true);
    expect(memoryCollapsed.querySelector('[aria-hidden="true"][data-tone="accent"]')).not.toBeNull();
    expect(tasksCollapsed.querySelector('[aria-hidden="true"][data-tone="accent"]')).toBeNull();
    expect(overviewCollapsed.querySelector('[aria-hidden="true"][data-tone="accent"]')).toBeNull();

    await act(async () => {
      fireEvent.focus(memoryCollapsed);
      await Promise.resolve();
    });
    expect(await screen.findByText('Memory (42)')).toBeTruthy();
  });

  it('supports Base UI Tabs keyboard navigation on desktop and mobile', async () => {
    const pressKey = async (el: Element, key: string) => {
      await act(async () => {
        fireEvent.keyDown(el, { key });
        await Promise.resolve();
      });
    };

    const { rerender } = render(<TabBar />);
    const overviewTab = document.getElementById(tabButtonId('telemetry'))!;
    expect(overviewTab.getAttribute('role')).toBe('tab');
    expect(overviewTab.getAttribute('aria-selected')).toBe('true');

    overviewTab.focus();
    await pressKey(overviewTab, 'ArrowDown');
    expect(document.activeElement?.id).toBe(tabButtonId('tasks'));
    expect(useConsoleStore.getState().ui.activeTab).toBe('tasks');

    await pressKey(document.activeElement!, 'ArrowUp');
    expect(document.activeElement?.id).toBe(tabButtonId('telemetry'));

    rerender(<TabBar mobile />);
    const mobileOverview = document.getElementById(tabButtonId('telemetry', true))!;
    mobileOverview.focus();
    await pressKey(mobileOverview, 'ArrowRight');
    expect(document.activeElement?.id).toBe(tabButtonId('tasks', true));
    expect(useConsoleStore.getState().ui.activeTab).toBe('tasks');
    await pressKey(document.activeElement!, 'ArrowLeft');
    expect(document.activeElement?.id).toBe(tabButtonId('telemetry', true));
    expect(useConsoleStore.getState().ui.activeTab).toBe('telemetry');
  });
});
