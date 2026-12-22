import { fetchEntityGraph, fetchFacts, fetchFactsCount } from '../../api/api';
import { syncResource } from '../../hooks/usePollingSync';
import { useConsoleStore } from '../../store/store';

// The archive's fetch. Deep links to #memory load full facts at boot; other tabs fetch only the
// count below until #memory is opened. The view re-runs syncFacts on first visit, SYNC, and RETRY.
export const syncFacts = syncResource(
  fetchFacts,
  (data) => useConsoleStore.getState().setFacts(data),
  (error) => useConsoleStore.getState().failFacts(error),
);

// Lightweight boot fetch for the Memory tab badge count on non-Memory routes.
export const syncFactsCount = syncResource(
  fetchFactsCount,
  (data) => useConsoleStore.getState().setFactsCount(data.total),
  () => {},
);

export const syncEntityGraph = syncResource(
  fetchEntityGraph,
  (data) => useConsoleStore.getState().setEntityGraph(data),
  (error) => useConsoleStore.getState().failEntityGraph(error),
);
