export type VMState = 'not_installed' | 'stopped' | 'starting' | 'running' | 'error';

export type ResourceProfile = 'standard' | 'compact' | 'custom';

export interface VMResources {
  readonly cpus: number;
  readonly memory_gib: number;
}

export interface ResourceLimits {
  readonly min_cpus: number;
  readonly max_cpus: number;
  readonly min_memory_gib: number;
  readonly max_memory_gib: number;
  readonly host_cpus: number;
  readonly host_memory_gib: number;
}

export interface BuildConcurrencySettings {
  readonly max_active_chunks: number;
  readonly configured: boolean;
  readonly min: number;
  readonly max: number;
  readonly bootstrap_default: number;
  readonly available: boolean;
}

export type DesktopView = 'popover' | 'settings' | 'onboarding';

export interface VersionInfo {
  readonly desktop_version: string;
  readonly vm_version: string;
}

export interface DesktopUpdateInfo {
  readonly current_version: string;
  readonly latest_version?: string;
  readonly release_url?: string;
  readonly update_available: boolean;
}

export interface VMUpdateInfo {
  readonly current_version: string;
  readonly latest_version?: string;
  readonly update_available: boolean;
}

export interface CorePinUpdateInfo {
  readonly available: boolean;
  readonly pinned: boolean;
  readonly current_commit?: string;
  readonly latest_commit?: string;
  readonly next_commit?: string;
  readonly pending_checkpoints?: number;
  readonly update_available: boolean;
  readonly changed_services?: readonly string[];
}

export interface CorePinPRResult {
  readonly number: number;
  readonly html_url: string;
  readonly branch: string;
  readonly direct_commit?: boolean;
}

export interface CorePinUpdateResult {
  readonly updated: boolean;
  readonly current_commit: string;
  readonly latest_commit: string;
  readonly next_commit?: string;
  readonly pending_checkpoints?: number;
  readonly changed_services?: readonly string[];
  readonly pr?: CorePinPRResult;
}

export interface AllUpdatesStatus {
  readonly desktop: DesktopUpdateInfo;
  readonly runtime: VMUpdateInfo;
  readonly core: CorePinUpdateInfo;
  readonly any_cluster: boolean;
  readonly any_update: boolean;
}

export interface ClusterUpdateResult {
  readonly runtime_updated: boolean;
  readonly core_updated: boolean;
  readonly core: CorePinUpdateResult;
}

export interface DesktopPrefs {
  readonly launch_at_login: boolean;
  readonly auto_start_vm: boolean;
  readonly keep_awake_on_power: boolean;
  readonly resource_profile?: ResourceProfile;
  readonly vm_cpus?: number;
  readonly vm_memory_gib?: number;
  readonly config_repo_url?: string;
}

export interface VMStatus {
  readonly state: VMState;
  readonly message?: string;
  readonly wizard_url?: string;
  readonly cpus?: number;
  readonly memory_gib?: number;
  readonly disk_gib?: number;
  readonly arch?: string;
}

export interface ProgressEvent {
  readonly stage: string;
  readonly percent: number;
  readonly indeterminate?: boolean;
  readonly non_cancellable?: boolean;
  readonly downloaded?: number;
  readonly total?: number;
  readonly bytes_per_sec?: number;
  readonly part_index?: number;
  readonly part_count?: number;
  readonly message?: string;
  readonly detail?: string;
  readonly started_at?: number;
}

export interface WizardSummary {
  readonly discord_channel_url?: string;
  readonly discord_web_url?: string;
  readonly discord_channel_name?: string;
  readonly connected_apps?: readonly string[];
}

export interface ServiceSnapshot {
  readonly status: VMStatus;
  readonly profile: ResourceProfile;
  readonly vm_resources?: VMResources;
  readonly resource_limits?: ResourceLimits;
  readonly supports_resource_profile: boolean;
  readonly supports_keep_awake: boolean;
  readonly supports_self_update?: boolean;
  readonly last_self_update_error?: string;
  readonly setup_complete: boolean;
  readonly config_repo_url?: string;
  readonly wizard?: WizardSummary;
  readonly progress?: ProgressEvent;
  readonly active_op?: string;
}

export type LogsViewState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly lines: readonly string[] }
  | { readonly kind: 'error'; readonly message: string };

export interface DesktopBridge {
  getStatus: () => Promise<VMStatus>;
  getSnapshot: () => Promise<ServiceSnapshot>;
  start: () => Promise<void>;
  stop: () => Promise<void>;
  restart: () => Promise<void>;
  reset: () => Promise<void>;
  openSetupWizard: () => Promise<string>;
  openConsole: () => Promise<string>;
  openDiscord: () => Promise<string>;
  openConnections: () => Promise<string>;
  getLogs: (lines: number) => Promise<readonly string[]>;
  setResourceProfile: (profile: ResourceProfile) => Promise<void>;
  setVMResources: (cpus: number, memoryGib: number) => Promise<void>;
  getBuildConcurrency: () => Promise<BuildConcurrencySettings>;
  setBuildConcurrency: (maxActiveChunks: number) => Promise<BuildConcurrencySettings>;
  getVersionInfo: () => Promise<VersionInfo>;
  repullVMImage: () => Promise<void>;
  cancelOperation: () => Promise<boolean>;
  getPreferences: () => Promise<DesktopPrefs>;
  setPreferences: (prefs: DesktopPrefs) => Promise<DesktopPrefs>;
  showSettings: () => Promise<void>;
  showOnboarding: () => Promise<void>;
  hide: () => Promise<void>;
  resizePopover?: (height: number) => Promise<void>;
  quit: () => Promise<void>;
  stopAndQuit: () => Promise<void>;
  checkForUpdate: () => Promise<DesktopUpdateInfo>;
  checkAllUpdates: () => Promise<AllUpdatesStatus>;
  applyClusterUpdates: () => Promise<ClusterUpdateResult>;
  updateDesktopApp?: () => Promise<boolean>;
  clearSelfUpdateError?: () => Promise<void>;
  openURL: (url: string) => Promise<void>;
  openLogFolder: () => Promise<void>;
  buildDiagnostics: () => Promise<string>;
  subscribe: (handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent | null) => void;
    onProfile: (profile: ResourceProfile) => void;
    onSnapshot?: (snapshot: ServiceSnapshot) => void;
    onLog?: (line: string) => void;
  }) => () => void;
}
