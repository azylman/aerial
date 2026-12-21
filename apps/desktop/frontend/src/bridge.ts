import { Call, Events } from '@wailsio/runtime';
import type {
  AllUpdatesStatus,
  BuildConcurrencySettings,
  ClusterUpdateResult,
  CorePinPRResult,
  CorePinUpdateInfo,
  CorePinUpdateResult,
  DesktopBridge,
  DesktopPrefs,
  DesktopUpdateInfo,
  ProgressEvent,
  ResourceLimits,
  ResourceProfile,
  ServiceSnapshot,
  VMResources,
  VMState,
  VMStatus,
  VMUpdateInfo,
  VersionInfo,
  WizardSummary,
} from './types';

const VALID_STATES: ReadonlySet<string> = new Set<VMState>([
  'not_installed',
  'stopped',
  'starting',
  'running',
  'error',
]);

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

export function parseVMStatus(value: unknown): VMStatus {
  if (!isRecord(value)) {
    return { state: 'not_installed' };
  }
  const rawState = typeof value.state === 'string' && VALID_STATES.has(value.state)
    ? (value.state as VMState)
    : 'not_installed';
  const result: {
    state: VMState;
    message?: string;
    wizard_url?: string;
    cpus?: number;
    memory_gib?: number;
    disk_gib?: number;
    arch?: string;
  } = { state: rawState };
  if (typeof value.message === 'string') result.message = value.message;
  if (typeof value.wizard_url === 'string') result.wizard_url = value.wizard_url;
  if (typeof value.cpus === 'number') result.cpus = value.cpus;
  if (typeof value.memory_gib === 'number') result.memory_gib = value.memory_gib;
  if (typeof value.disk_gib === 'number') result.disk_gib = value.disk_gib;
  if (typeof value.arch === 'string') result.arch = value.arch;
  return result;
}

export function parseProgressEvent(value: unknown): ProgressEvent | null {
  if (!isRecord(value) || typeof value.stage !== 'string') {
    return null;
  }
  const isIndeterminate = value.indeterminate === true;
  if (typeof value.percent !== 'number' && !isIndeterminate) {
    return null;
  }
  const rawPercent = typeof value.percent === 'number' && Number.isFinite(value.percent)
    ? value.percent
    : 0;
  const result: {
    stage: string;
    percent: number;
    indeterminate?: boolean;
    non_cancellable?: boolean;
    downloaded?: number;
    total?: number;
    bytes_per_sec?: number;
    part_index?: number;
    part_count?: number;
    message?: string;
    detail?: string;
    started_at?: number;
  } = {
    stage: value.stage,
    percent: Math.max(0, Math.min(100, rawPercent)),
  };
  if (typeof value.indeterminate === 'boolean') result.indeterminate = value.indeterminate;
  if (typeof value.non_cancellable === 'boolean') result.non_cancellable = value.non_cancellable;
  if (typeof value.downloaded === 'number' && Number.isFinite(value.downloaded) && value.downloaded >= 0) {
    result.downloaded = value.downloaded;
  }
  if (typeof value.total === 'number' && Number.isFinite(value.total) && value.total >= 0) {
    result.total = value.total;
  }
  if (
    typeof value.bytes_per_sec === 'number' &&
    Number.isFinite(value.bytes_per_sec) &&
    value.bytes_per_sec >= 0
  ) {
    result.bytes_per_sec = value.bytes_per_sec;
  }
  if (typeof value.part_index === 'number' && Number.isInteger(value.part_index) && value.part_index > 0) {
    result.part_index = value.part_index;
  }
  if (typeof value.part_count === 'number' && Number.isInteger(value.part_count) && value.part_count > 0) {
    result.part_count = value.part_count;
  }
  if (typeof value.message === 'string') result.message = value.message;
  if (typeof value.detail === 'string') result.detail = value.detail;
  if (typeof value.started_at === 'number' && Number.isFinite(value.started_at) && value.started_at > 0) {
    result.started_at = value.started_at;
  }
  return result;
}

export function parseResourceProfile(value: unknown): ResourceProfile | null {
  if (value === 'standard' || value === 'compact' || value === 'custom') {
    return value;
  }
  if (
    isRecord(value) &&
    (value.profile === 'standard' || value.profile === 'compact' || value.profile === 'custom')
  ) {
    return value.profile;
  }
  return null;
}

function isPositiveInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value > 0;
}

export function parseVMResources(value: unknown): VMResources | undefined {
  if (!isRecord(value) || !isPositiveInt(value.cpus) || !isPositiveInt(value.memory_gib)) {
    return undefined;
  }
  return {
    cpus: value.cpus,
    memory_gib: value.memory_gib,
  };
}

export function parseResourceLimits(value: unknown): ResourceLimits | undefined {
  if (
    !isRecord(value) ||
    !isPositiveInt(value.min_cpus) ||
    !isPositiveInt(value.max_cpus) ||
    !isPositiveInt(value.min_memory_gib) ||
    !isPositiveInt(value.max_memory_gib) ||
    !isPositiveInt(value.host_cpus) ||
    !isPositiveInt(value.host_memory_gib)
  ) {
    return undefined;
  }
  return {
    min_cpus: value.min_cpus,
    max_cpus: value.max_cpus,
    min_memory_gib: value.min_memory_gib,
    max_memory_gib: value.max_memory_gib,
    host_cpus: value.host_cpus,
    host_memory_gib: value.host_memory_gib,
  };
}

export function parseBuildConcurrencySettings(value: unknown): BuildConcurrencySettings {
  if (!isRecord(value)) {
    return {
      max_active_chunks: 1,
      configured: false,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: false,
    };
  }
  const min = isPositiveInt(value.min) ? value.min : 1;
  const max = isPositiveInt(value.max) ? value.max : 6;
  const bootstrapDefault = isPositiveInt(value.bootstrap_default) ? value.bootstrap_default : 1;
  const maxActiveChunks = isPositiveInt(value.max_active_chunks)
    ? value.max_active_chunks
    : bootstrapDefault;
  return {
    max_active_chunks: maxActiveChunks,
    configured: value.configured === true,
    min,
    max,
    bootstrap_default: bootstrapDefault,
    available: value.available === true,
  };
}

export function parseVersionInfo(value: unknown): VersionInfo {
  if (!isRecord(value)) {
    return { desktop_version: 'dev', vm_version: 'dev' };
  }
  return {
    desktop_version: typeof value.desktop_version === 'string' ? value.desktop_version : 'dev',
    vm_version: typeof value.vm_version === 'string' ? value.vm_version : 'dev',
  };
}

export function parseDesktopUpdateInfo(value: unknown): DesktopUpdateInfo {
  if (!isRecord(value)) {
    return { current_version: 'dev', update_available: false };
  }
  const result: {
    current_version: string;
    latest_version?: string;
    release_url?: string;
    update_available: boolean;
  } = {
    current_version: typeof value.current_version === 'string' ? value.current_version : 'dev',
    update_available: value.update_available === true,
  };
  if (typeof value.latest_version === 'string' && value.latest_version.length > 0) {
    result.latest_version = value.latest_version;
  }
  if (typeof value.release_url === 'string' && value.release_url.length > 0) {
    result.release_url = value.release_url;
  }
  return result;
}

export function parseVMUpdateInfo(value: unknown): VMUpdateInfo {
  if (!isRecord(value)) {
    return { current_version: 'dev', update_available: false };
  }
  const result: {
    current_version: string;
    latest_version?: string;
    update_available: boolean;
  } = {
    current_version: typeof value.current_version === 'string' ? value.current_version : 'dev',
    update_available: value.update_available === true,
  };
  if (typeof value.latest_version === 'string' && value.latest_version.length > 0) {
    result.latest_version = value.latest_version;
  }
  return result;
}

function parseStringList(value: unknown): readonly string[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const items = value
    .filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
    .map((item) => item.trim());
  return items.length > 0 ? items : undefined;
}

function parseOptionalTrimmedString(value: unknown): string | undefined {
  if (typeof value !== 'string') {
    return undefined;
  }
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

function parseOptionalPositiveInt(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isInteger(value) && value > 0
    ? value
    : undefined;
}

export function parseCorePinUpdateInfo(value: unknown): CorePinUpdateInfo {
  if (!isRecord(value)) {
    return { available: false, pinned: false, update_available: false };
  }
  const result: {
    available: boolean;
    pinned: boolean;
    current_commit?: string;
    latest_commit?: string;
    next_commit?: string;
    pending_checkpoints?: number;
    update_available: boolean;
    changed_services?: readonly string[];
  } = {
    available: value.available === true,
    pinned: value.pinned === true,
    update_available: value.update_available === true,
  };
  if (typeof value.current_commit === 'string' && value.current_commit.length > 0) {
    result.current_commit = value.current_commit;
  }
  if (typeof value.latest_commit === 'string' && value.latest_commit.length > 0) {
    result.latest_commit = value.latest_commit;
  }
  const nextCommit = parseOptionalTrimmedString(value.next_commit);
  if (nextCommit) {
    result.next_commit = nextCommit;
  }
  const pendingCheckpoints = parseOptionalPositiveInt(value.pending_checkpoints);
  if (pendingCheckpoints !== undefined) {
    result.pending_checkpoints = pendingCheckpoints;
  }
  const changed = parseStringList(value.changed_services);
  if (changed) {
    result.changed_services = changed;
  }
  return result;
}

function parseCorePinPRResult(value: unknown): CorePinPRResult | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  const number = typeof value.number === 'number' && Number.isInteger(value.number) && value.number >= 0
    ? value.number
    : 0;
  const htmlURL = typeof value.html_url === 'string' ? value.html_url : '';
  const branch = typeof value.branch === 'string' ? value.branch : '';
  if (number === 0 && htmlURL.length === 0 && branch.length === 0 && value.direct_commit !== true) {
    return undefined;
  }
  const result: {
    number: number;
    html_url: string;
    branch: string;
    direct_commit?: boolean;
  } = {
    number,
    html_url: htmlURL,
    branch,
  };
  if (value.direct_commit === true) {
    result.direct_commit = true;
  }
  return result;
}

export function parseCorePinUpdateResult(value: unknown): CorePinUpdateResult {
  if (!isRecord(value)) {
    return { updated: false, current_commit: '', latest_commit: '' };
  }
  const result: {
    updated: boolean;
    current_commit: string;
    latest_commit: string;
    next_commit?: string;
    pending_checkpoints?: number;
    changed_services?: readonly string[];
    pr?: CorePinPRResult;
  } = {
    updated: value.updated === true,
    current_commit: typeof value.current_commit === 'string' ? value.current_commit : '',
    latest_commit: typeof value.latest_commit === 'string' ? value.latest_commit : '',
  };
  const nextCommit = parseOptionalTrimmedString(value.next_commit);
  if (nextCommit) {
    result.next_commit = nextCommit;
  }
  const pendingCheckpoints = parseOptionalPositiveInt(value.pending_checkpoints);
  if (pendingCheckpoints !== undefined) {
    result.pending_checkpoints = pendingCheckpoints;
  }
  const changed = parseStringList(value.changed_services);
  if (changed) {
    result.changed_services = changed;
  }
  const pr = parseCorePinPRResult(value.pr);
  if (pr) {
    result.pr = pr;
  }
  return result;
}

export function parseAllUpdatesStatus(value: unknown): AllUpdatesStatus {
  if (!isRecord(value)) {
    return {
      desktop: parseDesktopUpdateInfo(null),
      runtime: parseVMUpdateInfo(null),
      core: parseCorePinUpdateInfo(null),
      any_cluster: false,
      any_update: false,
    };
  }
  const desktop = parseDesktopUpdateInfo(value.desktop);
  const runtime = parseVMUpdateInfo(value.runtime);
  const core = parseCorePinUpdateInfo(value.core);
  const anyCluster = value.any_cluster === true;
  const anyUpdate = value.any_update === true;
  return {
    desktop,
    runtime,
    core,
    any_cluster: anyCluster,
    any_update: anyUpdate,
  };
}

export function parseClusterUpdateResult(value: unknown): ClusterUpdateResult {
  if (!isRecord(value)) {
    return {
      runtime_updated: false,
      core_updated: false,
      core: parseCorePinUpdateResult(null),
    };
  }
  return {
    runtime_updated: value.runtime_updated === true,
    core_updated: value.core_updated === true,
    core: parseCorePinUpdateResult(value.core),
  };
}

export function parseDesktopPrefs(value: unknown): DesktopPrefs {
  if (!isRecord(value)) {
    return { launch_at_login: false, auto_start_vm: false, keep_awake_on_power: false };
  }
  const result: {
    launch_at_login: boolean;
    auto_start_vm: boolean;
    keep_awake_on_power: boolean;
    resource_profile?: ResourceProfile;
    vm_cpus?: number;
    vm_memory_gib?: number;
    config_repo_url?: string;
  } = {
    launch_at_login: value.launch_at_login === true,
    auto_start_vm: value.auto_start_vm === true,
    keep_awake_on_power: value.keep_awake_on_power === true,
  };
  const profile = parseResourceProfile(value.resource_profile);
  if (profile !== null) {
    result.resource_profile = profile;
  }
  if (isPositiveInt(value.vm_cpus)) {
    result.vm_cpus = value.vm_cpus;
  }
  if (isPositiveInt(value.vm_memory_gib)) {
    result.vm_memory_gib = value.vm_memory_gib;
  }
  if (typeof value.config_repo_url === 'string' && value.config_repo_url.trim().length > 0) {
    result.config_repo_url = value.config_repo_url.trim();
  }
  return result;
}

export function parseWizardSummary(value: unknown): WizardSummary | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  const result: {
    discord_channel_url?: string;
    discord_web_url?: string;
    discord_channel_name?: string;
    connected_apps?: readonly string[];
  } = {};
  if (typeof value.discord_channel_url === 'string' && value.discord_channel_url.trim().length > 0) {
    result.discord_channel_url = value.discord_channel_url.trim();
  }
  if (typeof value.discord_web_url === 'string' && value.discord_web_url.trim().length > 0) {
    result.discord_web_url = value.discord_web_url.trim();
  }
  if (typeof value.discord_channel_name === 'string' && value.discord_channel_name.trim().length > 0) {
    result.discord_channel_name = value.discord_channel_name.trim();
  }
  if (Array.isArray(value.connected_apps)) {
    const apps = value.connected_apps
      .filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
      .map((item) => item.trim());
    if (apps.length > 0) {
      result.connected_apps = apps;
    }
  }
  if (
    result.discord_channel_url === undefined &&
    result.discord_web_url === undefined &&
    result.discord_channel_name === undefined &&
    result.connected_apps === undefined
  ) {
    return undefined;
  }
  return result;
}

export function parseServiceSnapshot(value: unknown): ServiceSnapshot {
  if (!isRecord(value)) {
    return {
      status: { state: 'not_installed' },
      profile: 'standard',
      supports_resource_profile: true,
      supports_keep_awake: false,
      supports_self_update: false,
      setup_complete: false,
    };
  }
  const result: {
    status: VMStatus;
    profile: ResourceProfile;
    vm_resources?: VMResources;
    resource_limits?: ResourceLimits;
    supports_resource_profile: boolean;
    supports_keep_awake: boolean;
    supports_self_update: boolean;
    last_self_update_error?: string;
    setup_complete: boolean;
    config_repo_url?: string;
    wizard?: WizardSummary;
    progress?: ProgressEvent;
    active_op?: string;
  } = {
    status: parseVMStatus(value.status),
    profile: parseResourceProfile(value.profile) ?? 'standard',
    supports_resource_profile:
      typeof value.supports_resource_profile === 'boolean'
        ? value.supports_resource_profile
        : true,
    supports_keep_awake: value.supports_keep_awake === true,
    supports_self_update: value.supports_self_update === true,
    setup_complete: value.setup_complete === true,
  };
  const lastSelfUpdateError = parseOptionalTrimmedString(value.last_self_update_error);
  if (lastSelfUpdateError !== undefined) {
    result.last_self_update_error = lastSelfUpdateError;
  }
  const vmResources = parseVMResources(value.vm_resources);
  if (vmResources !== undefined) {
    result.vm_resources = vmResources;
  }
  const resourceLimits = parseResourceLimits(value.resource_limits);
  if (resourceLimits !== undefined) {
    result.resource_limits = resourceLimits;
  }
  if (typeof value.config_repo_url === 'string' && value.config_repo_url.trim().length > 0) {
    result.config_repo_url = value.config_repo_url.trim();
  }
  const wizard = parseWizardSummary(value.wizard);
  if (wizard !== undefined) {
    result.wizard = wizard;
  }
  if (value.progress != null) {
    const progress = parseProgressEvent(value.progress);
    if (progress !== null) {
      result.progress = progress;
    }
  }
  if (typeof value.active_op === 'string' && value.active_op.length > 0) {
    result.active_op = value.active_op;
  }
  return result;
}

async function callBackend(method: string, ...args: unknown[]): Promise<unknown> {
  return Call.ByName(`main.DesktopService.${method}`, ...args);
}

export const defaultDesktopBridge: DesktopBridge = {
  async getStatus() {
    const raw = await callBackend('Status');
    return parseVMStatus(raw);
  },
  async getSnapshot() {
    const raw = await callBackend('Snapshot');
    return parseServiceSnapshot(raw);
  },
  async start() {
    await callBackend('Start');
  },
  async stop() {
    await callBackend('Stop');
  },
  async restart() {
    await callBackend('Restart');
  },
  async reset() {
    await callBackend('Reset');
  },
  async openSetupWizard() {
    const raw = await callBackend('OpenSetupWizard');
    return typeof raw === 'string' ? raw : '';
  },
  async openConsole() {
    const raw = await callBackend('OpenConsole');
    return typeof raw === 'string' ? raw : '';
  },
  async openDiscord() {
    const raw = await callBackend('OpenDiscord');
    return typeof raw === 'string' ? raw : '';
  },
  async openConnections() {
    const raw = await callBackend('OpenConnections');
    return typeof raw === 'string' ? raw : '';
  },
  async getLogs(lines: number) {
    const raw = await callBackend('GetLogs', lines);
    if (!Array.isArray(raw)) {
      return [];
    }
    return raw.filter((line): line is string => typeof line === 'string');
  },
  async setResourceProfile(profile: ResourceProfile) {
    await callBackend('SetResourceProfile', profile);
  },
  async setVMResources(cpus: number, memoryGib: number) {
    await callBackend('SetVMResources', cpus, memoryGib);
  },
  async getBuildConcurrency() {
    const raw = await callBackend('GetBuildConcurrency');
    return parseBuildConcurrencySettings(raw);
  },
  async setBuildConcurrency(maxActiveChunks: number) {
    const raw = await callBackend('SetBuildConcurrency', maxActiveChunks);
    return parseBuildConcurrencySettings(raw);
  },
  async getVersionInfo() {
    const raw = await callBackend('VersionInfo');
    return parseVersionInfo(raw);
  },
  async repullVMImage() {
    await callBackend('RepullVMImage');
  },
  async cancelOperation() {
    const raw = await callBackend('CancelOperation');
    return raw === true;
  },
  async getPreferences() {
    const raw = await callBackend('GetPreferences');
    return parseDesktopPrefs(raw);
  },
  async setPreferences(prefs: DesktopPrefs) {
    const raw = await callBackend('SetPreferences', prefs);
    return parseDesktopPrefs(raw);
  },
  async showSettings() {
    await callBackend('ShowSettings');
  },
  async showOnboarding() {
    await callBackend('ShowOnboarding');
  },
  async hide() {
    await callBackend('Hide');
  },
  async resizePopover(height: number) {
    await callBackend('ResizePopover', Math.round(height));
  },
  async quit() {
    await callBackend('Quit');
  },
  async stopAndQuit() {
    await callBackend('StopAndQuit');
  },
  async checkForUpdate() {
    const raw = await callBackend('CheckForUpdate');
    return parseDesktopUpdateInfo(raw);
  },
  async checkAllUpdates() {
    const raw = await callBackend('CheckAllUpdates');
    return parseAllUpdatesStatus(raw);
  },
  async applyClusterUpdates() {
    const raw = await callBackend('ApplyClusterUpdates');
    return parseClusterUpdateResult(raw);
  },
  async updateDesktopApp() {
    const raw = await callBackend('UpdateDesktopApp');
    return raw === true;
  },
  async clearSelfUpdateError() {
    await callBackend('ClearSelfUpdateError');
  },
  async openURL(url: string) {
    await callBackend('OpenURL', url);
  },
  async openLogFolder() {
    await callBackend('OpenLogFolder');
  },
  async buildDiagnostics() {
    const raw = await callBackend('BuildDiagnostics');
    return typeof raw === 'string' ? raw : '';
  },
  subscribe(handlers) {
    const offStatus = Events.On('vm:status', (ev) => {
      handlers.onStatus(parseVMStatus(ev.data));
    });
    const offProgress = Events.On('vm:progress', (ev) => {
      if (ev.data == null) {
        handlers.onProgress(null);
        return;
      }
      const parsed = parseProgressEvent(ev.data);
      if (parsed) {
        handlers.onProgress(parsed);
      }
    });
    const offProfile = Events.On('vm:profile', (ev) => {
      const parsed = parseResourceProfile(ev.data);
      if (parsed) {
        handlers.onProfile(parsed);
      }
    });
    const offSnapshot = Events.On('vm:snapshot', (ev) => {
      handlers.onSnapshot?.(parseServiceSnapshot(ev.data));
    });
    const offLog = Events.On('vm:log', (ev) => {
      if (typeof ev.data === 'string' && ev.data.length > 0) {
        handlers.onLog?.(ev.data);
      }
    });
    return () => {
      offStatus();
      offProgress();
      offProfile();
      offSnapshot();
      offLog();
    };
  },
};
