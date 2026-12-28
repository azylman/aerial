import { useSyncExternalStore } from 'react';
import { fetchStartpageConfig, fetchStartpageWidgets } from '../../api/startpage';
import { syncResource } from '../../hooks/usePollingSync';
import { useConsoleStore } from '../../store/store';

// Boot fetches both resources in parallel with the Startpage chunk; a 2s freshness window lets
// StartpageView's mount-time poll reuse boot's settled response instead of fetching twice.
export const syncStartpageConfig = syncResource(
  fetchStartpageConfig,
  (data) => useConsoleStore.getState().setStartpageConfig(data),
  (error) => useConsoleStore.getState().failStartpageConfig(error),
  2000,
);

export const syncStartpageWidgets = syncResource(
  fetchStartpageWidgets,
  (data) => useConsoleStore.getState().setStartpageWidgets(data),
  (error) => useConsoleStore.getState().failStartpageWidgets(error),
  2000,
);

let inFlightRefreshes = 0;
const refreshListeners = new Set<() => void>();

function notifyRefresh(): void {
  for (const listener of refreshListeners) listener();
}

function subscribeRefresh(listener: () => void): () => void {
  refreshListeners.add(listener);
  return () => {
    refreshListeners.delete(listener);
  };
}

function isRefreshing(): boolean {
  return inFlightRefreshes > 0;
}

function refreshStartpage(): void {
  inFlightRefreshes += 1;
  notifyRefresh();
  const signal = new AbortController().signal;
  void Promise.allSettled([syncStartpageConfig(signal), syncStartpageWidgets(signal)]).finally(() => {
    inFlightRefreshes = Math.max(0, inFlightRefreshes - 1);
    notifyRefresh();
  });
}

/** Shared refresh trigger and in-flight state across StartpageApp header Refresh and view Retry. */
export function useStartpageRefresh(): { readonly refreshing: boolean; readonly refresh: () => void } {
  const refreshing = useSyncExternalStore(subscribeRefresh, isRefreshing);
  return { refreshing, refresh: refreshStartpage };
}
