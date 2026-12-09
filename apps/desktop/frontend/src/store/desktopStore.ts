import { create } from 'zustand';
import type { LogsViewState, MemoryProfile, ProgressEvent, VMStatus } from '../types';

export interface DesktopState {
  status: VMStatus;
  profile: MemoryProfile;
  progress: ProgressEvent | null;
  busyAction: string | null;
  errorMessage: string | null;
  logsOpen: boolean;
  logsState: LogsViewState;
  setStatus: (status: VMStatus) => void;
  setProfile: (profile: MemoryProfile) => void;
  setProgress: (progress: ProgressEvent | null) => void;
  setBusyAction: (action: string | null) => void;
  setErrorMessage: (message: string | null) => void;
  setLogsOpen: (open: boolean) => void;
  setLogsState: (state: LogsViewState) => void;
  resetStore: () => void;
}

const INITIAL_STATUS: VMStatus = Object.freeze({ state: 'not_installed' });
const INITIAL_LOGS: LogsViewState = Object.freeze({ kind: 'idle' });

export const useDesktopStore = create<DesktopState>()((set) => ({
  status: INITIAL_STATUS,
  profile: 'standard',
  progress: null,
  busyAction: null,
  errorMessage: null,
  logsOpen: false,
  logsState: INITIAL_LOGS,
  setStatus: (status) => set({ status }),
  setProfile: (profile) => set({ profile }),
  setProgress: (progress) => set({ progress }),
  setBusyAction: (busyAction) => set({ busyAction }),
  setErrorMessage: (errorMessage) => set({ errorMessage }),
  setLogsOpen: (logsOpen) => set({ logsOpen }),
  setLogsState: (logsState) => set({ logsState }),
  resetStore: () =>
    set({
      status: INITIAL_STATUS,
      profile: 'standard',
      progress: null,
      busyAction: null,
      errorMessage: null,
      logsOpen: false,
      logsState: INITIAL_LOGS,
    }),
}));
