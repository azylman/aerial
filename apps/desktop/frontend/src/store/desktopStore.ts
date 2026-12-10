import { create } from 'zustand';
import type {
  DesktopPrefs,
  LogsViewState,
  ProgressEvent,
  ResourceProfile,
  VMStatus,
  VersionInfo,
} from '../types';

export interface DesktopState {
  status: VMStatus;
  profile: ResourceProfile;
  versionInfo: VersionInfo | null;
  prefs: DesktopPrefs;
  progress: ProgressEvent | null;
  busyAction: string | null;
  errorMessage: string | null;
  logsOpen: boolean;
  logsState: LogsViewState;
  setStatus: (status: VMStatus) => void;
  setProfile: (profile: ResourceProfile) => void;
  setVersionInfo: (versionInfo: VersionInfo | null) => void;
  setPrefs: (prefs: DesktopPrefs) => void;
  setProgress: (progress: ProgressEvent | null) => void;
  setBusyAction: (action: string | null) => void;
  setErrorMessage: (message: string | null) => void;
  setLogsOpen: (open: boolean) => void;
  setLogsState: (state: LogsViewState) => void;
  resetStore: () => void;
}

const INITIAL_STATUS: VMStatus = Object.freeze({ state: 'not_installed' });
const INITIAL_PREFS: DesktopPrefs = Object.freeze({
  launch_at_login: false,
  auto_start_vm: false,
});
const INITIAL_LOGS: LogsViewState = Object.freeze({ kind: 'idle' });

export const useDesktopStore = create<DesktopState>()((set) => ({
  status: INITIAL_STATUS,
  profile: 'standard',
  versionInfo: null,
  prefs: INITIAL_PREFS,
  progress: null,
  busyAction: null,
  errorMessage: null,
  logsOpen: false,
  logsState: INITIAL_LOGS,
  setStatus: (status) => set({ status }),
  setProfile: (profile) => set({ profile }),
  setVersionInfo: (versionInfo) => set({ versionInfo }),
  setPrefs: (prefs) => set({ prefs }),
  setProgress: (progress) => set({ progress }),
  setBusyAction: (busyAction) => set({ busyAction }),
  setErrorMessage: (errorMessage) => set({ errorMessage }),
  setLogsOpen: (logsOpen) => set({ logsOpen }),
  setLogsState: (logsState) => set({ logsState }),
  resetStore: () =>
    set({
      status: INITIAL_STATUS,
      profile: 'standard',
      versionInfo: null,
      prefs: INITIAL_PREFS,
      progress: null,
      busyAction: null,
      errorMessage: null,
      logsOpen: false,
      logsState: INITIAL_LOGS,
    }),
}));
