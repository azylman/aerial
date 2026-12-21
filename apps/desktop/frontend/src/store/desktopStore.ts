import { create } from 'zustand';
import type {
  DesktopPrefs,
  LogsViewState,
  ProgressEvent,
  ResourceLimits,
  ResourceProfile,
  ServiceSnapshot,
  VMResources,
  VMState,
  VMStatus,
  VersionInfo,
  WizardSummary,
} from '../types';

function isTerminalForOp(op: string | null, state: VMState): boolean {
  if (state === 'error') {
    return true;
  }
  switch (op) {
    case 'start':
    case 'install':
      return state === 'running' || state === 'stopped' || state === 'not_installed';
    case 'stop':
      return state === 'stopped' || state === 'not_installed';
    case 'reset':
      return state === 'not_installed' || state === 'stopped';
    case 'restart':
      return state === 'running' || state === 'not_installed';
    default:
      return false;
  }
}

export interface DesktopState {
  status: VMStatus;
  statusLoaded: boolean;
  profile: ResourceProfile;
  vmResources: VMResources;
  resourceLimits: ResourceLimits | null;
  supportsResourceProfile: boolean;
  supportsKeepAwake: boolean;
  supportsSelfUpdate: boolean;
  lastSelfUpdateError: string | null;
  setupComplete: boolean;
  configRepoURL: string | null;
  wizard: WizardSummary | null;
  versionInfo: VersionInfo | null;
  prefs: DesktopPrefs;
  progress: ProgressEvent | null;
  busyAction: string | null;
  hydratedBusy: boolean;
  errorMessage: string | null;
  logsOpen: boolean;
  logsState: LogsViewState;
  setStatus: (status: VMStatus) => void;
  markStatusLoaded: () => void;
  hydrateSnapshot: (snapshot: ServiceSnapshot) => void;
  setProfile: (profile: ResourceProfile) => void;
  setVMResources: (resources: VMResources) => void;
  setSupportsResourceProfile: (supported: boolean) => void;
  setVersionInfo: (versionInfo: VersionInfo | null) => void;
  setPrefs: (prefs: DesktopPrefs) => void;
  setProgress: (progress: ProgressEvent | null) => void;
  setBusyAction: (action: string | null) => void;
  setErrorMessage: (message: string | null) => void;
  setLastSelfUpdateError: (message: string | null) => void;
  setLogsOpen: (open: boolean) => void;
  setLogsState: (state: LogsViewState) => void;
  appendLogLine: (line: string) => void;
  resetStore: () => void;
}

const INITIAL_STATUS: VMStatus = Object.freeze({ state: 'not_installed' });
const INITIAL_VM_RESOURCES: VMResources = Object.freeze({ cpus: 4, memory_gib: 16 });
const COMPACT_VM_RESOURCES: VMResources = Object.freeze({ cpus: 2, memory_gib: 8 });
const INITIAL_PREFS: DesktopPrefs = Object.freeze({
  launch_at_login: false,
  auto_start_vm: false,
  keep_awake_on_power: false,
});
const INITIAL_LOGS: LogsViewState = Object.freeze({ kind: 'idle' });
const MAX_LOG_LINES = 500;

function defaultResourcesForProfile(profile: ResourceProfile): VMResources {
  return profile === 'compact' ? COMPACT_VM_RESOURCES : INITIAL_VM_RESOURCES;
}

export const useDesktopStore = create<DesktopState>()((set) => ({
  status: INITIAL_STATUS,
  statusLoaded: false,
  profile: 'standard',
  vmResources: INITIAL_VM_RESOURCES,
  resourceLimits: null,
  supportsResourceProfile: true,
  supportsKeepAwake: false,
  supportsSelfUpdate: false,
  lastSelfUpdateError: null,
  setupComplete: false,
  configRepoURL: null,
  wizard: null,
  versionInfo: null,
  prefs: INITIAL_PREFS,
  progress: null,
  busyAction: null,
  hydratedBusy: false,
  errorMessage: null,
  logsOpen: false,
  logsState: INITIAL_LOGS,
  setStatus: (status) =>
    set((state) => {
      const clearHydrated = state.hydratedBusy && isTerminalForOp(state.busyAction, status.state);
      return {
        status,
        statusLoaded: true,
        ...(clearHydrated ? { busyAction: null, hydratedBusy: false } : {}),
      };
    }),
  markStatusLoaded: () => set({ statusLoaded: true }),
  hydrateSnapshot: (snapshot) => {
    const activeOp = snapshot.active_op && snapshot.active_op.length > 0 ? snapshot.active_op : null;
    const configRepoURL =
      snapshot.config_repo_url && snapshot.config_repo_url.trim().length > 0
        ? snapshot.config_repo_url.trim()
        : null;
    const lastSelfUpdateError =
      snapshot.last_self_update_error && snapshot.last_self_update_error.trim().length > 0
        ? snapshot.last_self_update_error.trim()
        : null;
    set((state) => ({
      status: snapshot.status,
      statusLoaded: true,
      profile: snapshot.profile,
      vmResources:
        snapshot.vm_resources ??
        (snapshot.profile === 'custom'
          ? state.vmResources
          : defaultResourcesForProfile(snapshot.profile)),
      resourceLimits: snapshot.resource_limits ?? state.resourceLimits,
      supportsResourceProfile: snapshot.supports_resource_profile,
      supportsKeepAwake: snapshot.supports_keep_awake,
      supportsSelfUpdate: snapshot.supports_self_update === true,
      lastSelfUpdateError,
      setupComplete: snapshot.setup_complete,
      configRepoURL,
      wizard: snapshot.wizard ?? null,
      progress: snapshot.progress ?? null,
      busyAction: activeOp,
      hydratedBusy: activeOp !== null,
    }));
  },
  setProfile: (profile) =>
    set((state) => ({
      profile,
      vmResources:
        profile === 'custom' ? state.vmResources : defaultResourcesForProfile(profile),
    })),
  setVMResources: (vmResources) =>
    set({
      vmResources,
      profile:
        vmResources.cpus === 4 && vmResources.memory_gib === 16
          ? 'standard'
          : vmResources.cpus === 2 && vmResources.memory_gib === 8
            ? 'compact'
            : 'custom',
    }),
  setSupportsResourceProfile: (supportsResourceProfile) => set({ supportsResourceProfile }),
  setVersionInfo: (versionInfo) => set({ versionInfo }),
  setPrefs: (prefs) => set({ prefs }),
  setProgress: (progress) =>
    set((state) => ({
      progress,
      ...(progress === null && state.hydratedBusy ? { busyAction: null, hydratedBusy: false } : {}),
    })),
  setBusyAction: (busyAction) => set({ busyAction, hydratedBusy: false }),
  setErrorMessage: (errorMessage) => set({ errorMessage }),
  setLastSelfUpdateError: (lastSelfUpdateError) => set({ lastSelfUpdateError }),
  setLogsOpen: (logsOpen) => set({ logsOpen }),
  setLogsState: (logsState) => set({ logsState }),
  appendLogLine: (line) => {
    if (line.length === 0) {
      return;
    }
    set((state) => {
      if (state.logsState.kind === 'ready') {
        const nextLines =
          state.logsState.lines.length >= MAX_LOG_LINES
            ? [...state.logsState.lines.slice(-(MAX_LOG_LINES - 1)), line]
            : [...state.logsState.lines, line];
        return {
          logsState: {
            kind: 'ready',
            lines: nextLines,
          },
        };
      }
      if (state.logsOpen && state.logsState.kind === 'idle') {
        return {
          logsState: {
            kind: 'ready',
            lines: [line],
          },
        };
      }
      return state;
    });
  },
  resetStore: () =>
    set({
      status: INITIAL_STATUS,
      statusLoaded: false,
      profile: 'standard',
      vmResources: INITIAL_VM_RESOURCES,
      resourceLimits: null,
      supportsResourceProfile: true,
      supportsKeepAwake: false,
      supportsSelfUpdate: false,
      lastSelfUpdateError: null,
      setupComplete: false,
      configRepoURL: null,
      wizard: null,
      versionInfo: null,
      prefs: INITIAL_PREFS,
      progress: null,
      busyAction: null,
      hydratedBusy: false,
      errorMessage: null,
      logsOpen: false,
      logsState: INITIAL_LOGS,
    }),
}));
