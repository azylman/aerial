import { fetchEntityGraph, fetchFacts } from '../../api/api';
import { syncResource } from '../../hooks/usePollingSync';
import { useConsoleStore } from '../../store/store';

// The archive's fetch. The shell loads facts once at boot for the
// tab badge; the view re-runs this for SYNC ARCHIVE, RETRY and when opened after a failed load.
export const syncFacts = syncResource(
  fetchFacts,
  (data) => useConsoleStore.getState().setFacts(data),
  (error) => useConsoleStore.getState().failFacts(error),
);

export const syncEntityGraph = syncResource(
  fetchEntityGraph,
  (data) => useConsoleStore.getState().setEntityGraph(data),
  (error) => useConsoleStore.getState().failEntityGraph(error),
);
