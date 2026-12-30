import { useEffect } from 'react';
import { type TabId, useConsoleStore } from '../store/store';

// Hash routing for Console routes: every tab owns `#<id>`, unknown or empty hashes land on
// 'telemetry', and the hash is rewritten to the canonical form on load.

export const TAB_IDS = [
  'telemetry',
  'tasks',
  'schedules',
  'memory',
  'builds',
  'docket',
] as const satisfies readonly TabId[];

/** Returns true when the current URL belongs to the Aerial Console shell rather than Startpage. */
export function isConsoleRoute(
  pathname: string = window.location.pathname,
  hostname: string = window.location.hostname,
): boolean {
  return pathname.startsWith('/console') || hostname.startsWith('console.');
}

export function tabFromHash(hash: string): TabId {
  return TAB_IDS.find((id) => hashForTab(id) === hash) ?? 'telemetry';
}

export function hashForTab(tab: TabId): string {
  return `#${tab}`;
}

function writeHash(tab: TabId): void {
  const hash = hashForTab(tab);
  if (window.location.hash !== hash) window.location.hash = hash;
}

function replaceHash(tab: TabId): void {
  const hash = hashForTab(tab);
  if (window.location.hash !== hash) {
    window.history.replaceState(
      window.history.state,
      '',
      `${window.location.pathname}${window.location.search}${hash}`,
    );
  }
}

function followHash(): TabId {
  const tab = tabFromHash(window.location.hash);
  useConsoleStore.getState().setActiveTab(tab);
  return tab;
}

/**
 * Seeds the ui slice from the URL before the first render, so a deep link to `#memory` mounts
 * (and lazy-loads) only the memory view instead of flashing telemetry first. Returns that tab.
 */
export function initRouteFromLocation(): TabId {
  return followHash();
}

/**
 * Two-way binding between `location.hash` and the ui slice's active tab. Navigation goes through
 * the store (`setActiveTab`); store changes are mirrored into the hash (adding a history entry)
 * and back/forward or manual hash edits flow back via `hashchange`. Canonicalising an empty or
 * unknown hash on mount or `hashchange` uses `history.replaceState` so it never pushes an extra
 * history entry that traps browser Back navigation.
 */
export function useHashRoute(): TabId {
  const activeTab = useConsoleStore((s) => s.ui.activeTab);

  useEffect(() => {
    let syncingFromHash = false;
    const syncFromHash = (): void => {
      syncingFromHash = true;
      try {
        replaceHash(followHash());
      } finally {
        syncingFromHash = false;
      }
    };

    syncFromHash();
    window.addEventListener('hashchange', syncFromHash);
    const unsubscribe = useConsoleStore.subscribe((state, prev) => {
      if (!syncingFromHash && state.ui.activeTab !== prev.ui.activeTab) {
        writeHash(state.ui.activeTab);
      }
    });
    return () => {
      window.removeEventListener('hashchange', syncFromHash);
      unsubscribe();
    };
  }, []);

  return activeTab;
}
