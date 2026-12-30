import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { type TabId, useConsoleStore } from '../store/store';
import { hashForTab, initRouteFromLocation, isConsoleRoute, tabFromHash, useHashRoute } from './useHashRoute';

describe('isConsoleRoute', () => {
  it.each([
    { pathname: '/console/', hostname: 'lab.example.test', want: true },
    { pathname: '/console', hostname: 'lab.example.test', want: true },
    { pathname: '/', hostname: 'console.lan.example.test', want: true },
    { pathname: '/', hostname: 'lab.example.test', want: false },
  ] as const)('$pathname on $hostname -> $want', ({ pathname, hostname, want }) => {
    expect(isConsoleRoute(pathname, hostname)).toBe(want);
  });
});

// Expected hash names and default tab.
describe('tabFromHash', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', '/console/next/');
  });

  it.each([
    { hash: '#telemetry', want: 'telemetry' },
    { hash: '#tasks', want: 'tasks' },
    { hash: '#schedules', want: 'schedules' },
    { hash: '#memory', want: 'memory' },
    { hash: '#builds', want: 'builds' },
    { hash: '#docket', want: 'docket' },
    { hash: '#startpage', want: 'telemetry' },
    { hash: '', want: 'telemetry' },
    { hash: '#', want: 'telemetry' },
    { hash: '#MEMORY', want: 'telemetry' },
    { hash: '#memory/extra', want: 'telemetry' },
  ])('$hash -> $want', ({ hash, want }) => {
    expect(tabFromHash(hash)).toBe(want);
  });
});

describe('hashForTab', () => {
  it.each([
    { tab: 'telemetry', want: '#telemetry' },
    { tab: 'builds', want: '#builds' },
  ] as const)('$tab -> $want', ({ tab, want }) => {
    expect(hashForTab(tab)).toBe(want);
  });
});

interface HookRow {
  name: string;
  initialHash: string;
  /** Applied after mount: a store navigation or a manual hash edit. */
  navigate: { readonly tab: TabId } | { readonly hash: string } | null;
  wantTab: TabId;
  wantHash: string;
}

const hookRows: HookRow[] = [
  { name: 'empty hash is canonicalised to telemetry', initialHash: '', navigate: null, wantTab: 'telemetry', wantHash: '#telemetry' },
  { name: 'deep link selects its tab', initialHash: '#memory', navigate: null, wantTab: 'memory', wantHash: '#memory' },
  { name: 'unknown hash falls back to telemetry', initialHash: '#nope', navigate: null, wantTab: 'telemetry', wantHash: '#telemetry' },
  { name: 'store navigation writes the hash', initialHash: '#telemetry', navigate: { tab: 'builds' }, wantTab: 'builds', wantHash: '#builds' },
  { name: 'hashchange follows back/forward', initialHash: '#telemetry', navigate: { hash: '#schedules' }, wantTab: 'schedules', wantHash: '#schedules' },
  { name: 'hashchange to junk lands on telemetry', initialHash: '#tasks', navigate: { hash: '#junk' }, wantTab: 'telemetry', wantHash: '#telemetry' },
];

describe('useHashRoute', () => {
  beforeEach(() => {
    useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  });

  it.each(hookRows)('$name', ({ initialHash, navigate, wantTab, wantHash }) => {
    window.history.replaceState(null, '', `/console/next/${initialHash}`);
    initRouteFromLocation();
    const { result, unmount } = renderHook(() => useHashRoute());

    act(() => {
      if (navigate === null) return;
      if ('tab' in navigate) {
        useConsoleStore.getState().setActiveTab(navigate.tab);
      } else {
        window.history.replaceState(null, '', `/console/next/${navigate.hash}`);
        window.dispatchEvent(new HashChangeEvent('hashchange'));
      }
    });

    expect(result.current).toBe(wantTab);
    expect(useConsoleStore.getState().ui.activeTab).toBe(wantTab);
    expect(window.location.hash).toBe(wantHash);

    unmount();
    // After unmount neither direction is wired up any more.
    act(() => useConsoleStore.getState().setActiveTab(wantTab === 'tasks' ? 'memory' : 'tasks'));
    expect(window.location.hash).toBe(wantHash);
  });

  it('canonicalises empty mount hash via replaceState without pushing a history entry', () => {
    window.history.replaceState({ from: 'startpage' }, '', '/console/?foo=1');
    const historyLengthBefore = window.history.length;
    const replaceSpy = vi.spyOn(window.history, 'replaceState');
    initRouteFromLocation();

    const { unmount } = renderHook(() => useHashRoute());

    expect(window.location.pathname).toBe('/console/');
    expect(window.location.search).toBe('?foo=1');
    expect(window.location.hash).toBe('#telemetry');
    expect(window.history.length).toBe(historyLengthBefore);
    expect(replaceSpy).toHaveBeenCalledWith({ from: 'startpage' }, '', '/console/?foo=1#telemetry');

    replaceSpy.mockRestore();
    unmount();
  });

  it('canonicalises unknown hashchange via replaceState without pushing a history entry', () => {
    window.history.replaceState(null, '', '/console/#tasks');
    initRouteFromLocation();
    const { result, unmount } = renderHook(() => useHashRoute());
    const historyLengthBefore = window.history.length;
    const replaceSpy = vi.spyOn(window.history, 'replaceState');

    act(() => {
      window.history.replaceState(null, '', '/console/#junk');
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });

    expect(result.current).toBe('telemetry');
    expect(window.location.hash).toBe('#telemetry');
    expect(window.history.length).toBe(historyLengthBefore);
    expect(replaceSpy).toHaveBeenLastCalledWith(null, '', '/console/#telemetry');

    replaceSpy.mockRestore();
    unmount();
  });
});
