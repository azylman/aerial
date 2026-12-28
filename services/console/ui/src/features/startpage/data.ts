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
