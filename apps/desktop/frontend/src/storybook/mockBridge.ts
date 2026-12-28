import { useDesktopStore } from '../store/desktopStore';
import type {
  AllUpdatesStatus,
  BuildConcurrencySettings,
  DesktopBridge,
  DesktopPrefs,
  LogsViewState,
  ProgressEvent,
  ResourceLimits,
  ResourceProfile,
  ServiceSnapshot,
  VMResources,
  VMStatus,
  VersionInfo,
  WizardSummary,
} from '../types';

export const MOCK_VERSION_INFO: VersionInfo = Object.freeze({
  desktop_version: 'v0.2.107',
  vm_version: 'v0.2.104',
});

export const MOCK_RESOURCE_LIMITS: ResourceLimits = Object.freeze({
  min_cpus: 2,
  max_cpus: 12,
  min_memory_gib: 4,
  max_memory_gib: 32,
  host_cpus: 14,
  host_memory_gib: 36,
});

export const MOCK_VM_RESOURCES: VMResources = Object.freeze({
  cpus: 4,
  memory_gib: 12,
});

export const MOCK_BUILD_CONCURRENCY: BuildConcurrencySettings = Object.freeze({
  max_active_chunks: 2,
  configured: true,
  min: 1,
  max: 6,
  bootstrap_default: 1,
  available: true,
});

export const MOCK_BUILD_CONCURRENCY_UNAVAILABLE: BuildConcurrencySettings = Object.freeze({
  max_active_chunks: 1,
  configured: false,
  min: 1,
  max: 6,
  bootstrap_default: 1,
  available: false,
});

export const MOCK_PREFS: DesktopPrefs = Object.freeze({
  launch_at_login: true,
  auto_start_vm: true,
  keep_awake_on_power: true,
  resource_profile: 'custom',
  vm_cpus: 4,
  vm_memory_gib: 12,
  config_repo_url: 'https://github.com/example/aerial-config',
});

export const MOCK_WIZARD_SUMMARY: WizardSummary = Object.freeze({
  discord_channel_url: 'discord://discord.com/channels/100000000000000000/200000000000000000',
  discord_web_url: 'https://discord.com/channels/100000000000000000/200000000000000000',
  discord_channel_name: 'aerial',
  connected_apps: Object.freeze(['Discord', 'Home Assistant', 'Google Workspace']),
});

export const MOCK_LOG_LINES: readonly string[] = Object.freeze([
  '09:14:02 [vm] Virtual machine booted (4 vCPU, 12 GiB RAM, arm64)',
  '09:14:05 [k3s] Control plane ready on 127.0.0.1:6443',
  '09:14:08 [postgres] Primary database accepting connections',
  '09:14:10 [nats] JetStream cluster initialized (1 stream, 3 consumers)',
  '09:14:12 [restate] Durable runtime listening on :9070',
  '09:14:15 [flux] Reconciliation complete: core-apps synced at a1b2c3d',
  '09:14:18 [eri] HTTP ingress ready on :8080',
  '09:14:19 [synapse] Discord gateway connected to #aerial',
  '09:14:22 [console] Web console serving at http://127.0.0.1:30080/console/',
  '09:14:25 [health] All 9 core services report healthy',
]);

export const MOCK_DIAGNOSTICS_REPORT = [
  'Aerial Desktop Diagnostics',
  'Desktop Version: v0.2.107',
  'Runtime Version: v0.2.104',
  'VM State: running (4 vCPU / 12 GiB RAM)',
  'Config Repo: https://github.com/example/aerial-config',
  'Core Commit: a1b2c3d',
  '',
  'Recent Logs:',
  ...MOCK_LOG_LINES.slice(-5),
].join('\n');

export const MOCK_DOWNLOAD_PROGRESS: ProgressEvent = Object.freeze({
  stage: 'downloading',
  percent: 62,
  downloaded: 1_550_000_000,
  total: 2_500_000_000,
  bytes_per_sec: 48_000_000,
  part_index: 1,
  part_count: 2,
  message: 'Downloading local runtime...',
  detail: 'aerial-runtime-arm64.tar.zst',
});

export const MOCK_UPDATES_NONE: AllUpdatesStatus = Object.freeze({
  desktop: Object.freeze({
    current_version: 'v0.2.107',
    update_available: false,
  }),
  runtime: Object.freeze({
    current_version: 'v0.2.104',
    update_available: false,
  }),
  core: Object.freeze({
    available: true,
    pinned: true,
    current_commit: 'a1b2c3d4e5f6',
    latest_commit: 'a1b2c3d4e5f6',
    update_available: false,
  }),
  any_cluster: false,
  any_update: false,
});

export const MOCK_UPDATES_AVAILABLE: AllUpdatesStatus = Object.freeze({
  desktop: Object.freeze({
    current_version: 'v0.2.107',
    latest_version: 'v0.2.108',
    release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v0.2.108',
    update_available: true,
  }),
  runtime: Object.freeze({
    current_version: 'v0.2.104',
    latest_version: 'v0.2.105',
    update_available: true,
  }),
  core: Object.freeze({
    available: true,
    pinned: true,
    current_commit: 'a1b2c3d4e5f6',
    latest_commit: 'e4f5a6b7c8d9',
    update_available: true,
    changed_services: Object.freeze(['eri', 'synapse', 'console']),
  }),
  any_cluster: true,
  any_update: true,
});

export const MOCK_UPDATES_CHECKPOINT: AllUpdatesStatus = Object.freeze({
  desktop: Object.freeze({
    current_version: 'v0.2.107',
    latest_version: 'v0.2.108',
    release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v0.2.108',
    update_available: true,
  }),
  runtime: Object.freeze({
    current_version: 'v0.2.104',
    update_available: false,
  }),
  core: Object.freeze({
    available: true,
    pinned: true,
    current_commit: 'a1b2c3d4e5f6',
    latest_commit: 'e4f5a6b7c8d9',
    next_commit: 'c7d8e9f0a1b2',
    pending_checkpoints: 2,
    update_available: true,
    changed_services: Object.freeze(['haro', 'coven']),
  }),
  any_cluster: true,
  any_update: true,
});

export const MOCK_SNAPSHOT_RUNNING: ServiceSnapshot = Object.freeze({
  status: Object.freeze({
    state: 'running',
    cpus: 4,
    memory_gib: 12,
    disk_gib: 40,
    arch: 'arm64',
  }),
  profile: 'custom',
  vm_resources: MOCK_VM_RESOURCES,
  resource_limits: MOCK_RESOURCE_LIMITS,
  supports_resource_profile: true,
  supports_keep_awake: true,
  supports_self_update: true,
  setup_complete: true,
  config_repo_url: 'https://github.com/example/aerial-config',
  wizard: MOCK_WIZARD_SUMMARY,
});

export const MOCK_SNAPSHOT_STOPPED: ServiceSnapshot = Object.freeze({
  ...MOCK_SNAPSHOT_RUNNING,
  status: Object.freeze({
    state: 'stopped',
    cpus: 4,
    memory_gib: 12,
    disk_gib: 40,
    arch: 'arm64',
  }),
});

export const MOCK_SNAPSHOT_SETUP_PENDING: ServiceSnapshot = Object.freeze({
  ...MOCK_SNAPSHOT_RUNNING,
  setup_complete: false,
});

export const MOCK_SNAPSHOT_INSTALLING: ServiceSnapshot = Object.freeze({
  status: Object.freeze({
    state: 'starting',
    arch: 'arm64',
  }),
  profile: 'standard',
  vm_resources: Object.freeze({ cpus: 4, memory_gib: 16 }),
  resource_limits: MOCK_RESOURCE_LIMITS,
  supports_resource_profile: true,
  supports_keep_awake: true,
  supports_self_update: true,
  setup_complete: false,
  progress: MOCK_DOWNLOAD_PROGRESS,
  active_op: 'install',
});

export const MOCK_SNAPSHOT_ERROR: ServiceSnapshot = Object.freeze({
  ...MOCK_SNAPSHOT_RUNNING,
  status: Object.freeze({
    state: 'error',
    message: 'Local VM failed to start: port 6443 is already in use.',
  }),
  last_self_update_error: 'Signature verification failed while staging Desktop v0.2.108.',
});

export const MOCK_SNAPSHOT_ONBOARDING_WELCOME: ServiceSnapshot = Object.freeze({
  status: Object.freeze({
    state: 'not_installed',
    arch: 'arm64',
  }),
  profile: 'standard',
  vm_resources: Object.freeze({ cpus: 4, memory_gib: 16 }),
  resource_limits: MOCK_RESOURCE_LIMITS,
  supports_resource_profile: true,
  supports_keep_awake: true,
  supports_self_update: true,
  setup_complete: false,
});

export const MOCK_SNAPSHOT_ONBOARDING_READY: ServiceSnapshot = Object.freeze({
  ...MOCK_SNAPSHOT_ONBOARDING_WELCOME,
  status: Object.freeze({
    state: 'running',
    cpus: 4,
    memory_gib: 16,
    disk_gib: 40,
    arch: 'arm64',
  }),
});

export const MOCK_SNAPSHOT_ONBOARDING_ERROR: ServiceSnapshot = Object.freeze({
  ...MOCK_SNAPSHOT_ONBOARDING_WELCOME,
  status: Object.freeze({
    state: 'error',
    message: 'Download interrupted before verification completed.',
  }),
});

export interface DesktopStorySeed {
  readonly snapshot: ServiceSnapshot;
  readonly versionInfo?: VersionInfo | null;
  readonly prefs?: DesktopPrefs;
  readonly errorMessage?: string | null;
  readonly logsOpen?: boolean;
  readonly logsState?: LogsViewState;
}

export function seedDesktopStore(seed: DesktopStorySeed): void {
  const store = useDesktopStore.getState();
  store.resetStore();
  store.hydrateSnapshot(seed.snapshot);
  store.setVersionInfo(seed.versionInfo === undefined ? MOCK_VERSION_INFO : seed.versionInfo);
  store.setPrefs(seed.prefs ?? MOCK_PREFS);
  if (seed.errorMessage !== undefined) {
    store.setErrorMessage(seed.errorMessage);
  }
  if (seed.logsOpen !== undefined) {
    store.setLogsOpen(seed.logsOpen);
  }
  if (seed.logsState !== undefined) {
    store.setLogsState(seed.logsState);
  }
}

export interface MockBridgeOptions {
  readonly snapshot?: ServiceSnapshot;
  readonly versionInfo?: VersionInfo;
  readonly prefs?: DesktopPrefs;
  readonly updates?: AllUpdatesStatus;
  readonly buildConcurrency?: BuildConcurrencySettings;
  readonly logLines?: readonly string[];
  readonly logError?: string;
}

type BridgeHandlers = Parameters<DesktopBridge['subscribe']>[0];

function profileForResources(cpus: number, memoryGib: number): ResourceProfile {
  if (cpus === 4 && memoryGib === 16) {
    return 'standard';
  }
  if (cpus === 2 && memoryGib === 8) {
    return 'compact';
  }
  return 'custom';
}

export function createMockDesktopBridge(options: MockBridgeOptions = {}): DesktopBridge {
  let snapshot: ServiceSnapshot = options.snapshot ?? MOCK_SNAPSHOT_RUNNING;
  let prefs: DesktopPrefs = options.prefs ?? MOCK_PREFS;
  let updates: AllUpdatesStatus = options.updates ?? MOCK_UPDATES_NONE;
  let buildConcurrency: BuildConcurrencySettings =
    options.buildConcurrency ?? MOCK_BUILD_CONCURRENCY;
  const versionInfo: VersionInfo = options.versionInfo ?? MOCK_VERSION_INFO;
  const logLines: readonly string[] = options.logLines ?? MOCK_LOG_LINES;
  const subscribers = new Set<BridgeHandlers>();

  function emitStatus(nextStatus: VMStatus) {
    snapshot = { ...snapshot, status: nextStatus };
    for (const handler of subscribers) {
      handler.onStatus(nextStatus);
    }
  }

  function emitSnapshot(nextSnapshot: ServiceSnapshot) {
    snapshot = nextSnapshot;
    for (const handler of subscribers) {
      handler.onSnapshot?.(nextSnapshot);
    }
  }

  function withoutActiveOp(base: ServiceSnapshot): ServiceSnapshot {
    const { active_op: _activeOp, progress: _progress, ...rest } = base;
    return rest;
  }

  return {
    async getStatus() {
      return snapshot.status;
    },
    async getSnapshot() {
      return snapshot;
    },
    async start() {
      emitStatus({
        ...snapshot.status,
        state: 'running',
        cpus: snapshot.vm_resources?.cpus ?? 4,
        memory_gib: snapshot.vm_resources?.memory_gib ?? 12,
      });
    },
    async stop() {
      emitStatus({
        ...snapshot.status,
        state: 'stopped',
      });
    },
    async restart() {
      emitStatus({
        ...snapshot.status,
        state: 'running',
      });
    },
    async reset() {
      emitSnapshot(MOCK_SNAPSHOT_ONBOARDING_WELCOME);
    },
    async openSetupWizard() {
      return 'http://127.0.0.1:30090/?token=preview';
    },
    async openConsole() {
      return 'http://127.0.0.1:30080/console/';
    },
    async openDiscord() {
      return MOCK_WIZARD_SUMMARY.discord_channel_url ?? '';
    },
    async openConnections() {
      return 'http://127.0.0.1:30090/connections';
    },
    async getLogs(lines) {
      if (options.logError) {
        throw new Error(options.logError);
      }
      return logLines.slice(-Math.max(1, lines));
    },
    async setResourceProfile(profile) {
      const nextResources =
        profile === 'compact'
          ? { cpus: 2, memory_gib: 8 }
          : profile === 'standard'
            ? { cpus: 4, memory_gib: 16 }
            : (snapshot.vm_resources ?? MOCK_VM_RESOURCES);
      snapshot = { ...snapshot, profile, vm_resources: nextResources };
      for (const handler of subscribers) {
        handler.onProfile(profile);
      }
    },
    async setVMResources(cpus, memoryGib) {
      const nextProfile = profileForResources(cpus, memoryGib);
      snapshot = {
        ...snapshot,
        profile: nextProfile,
        vm_resources: { cpus, memory_gib: memoryGib },
      };
      for (const handler of subscribers) {
        handler.onProfile(nextProfile);
      }
    },
    async getBuildConcurrency() {
      return buildConcurrency;
    },
    async setBuildConcurrency(maxActiveChunks) {
      buildConcurrency = {
        ...buildConcurrency,
        max_active_chunks: maxActiveChunks,
        configured: true,
      };
      return buildConcurrency;
    },
    async getVersionInfo() {
      return versionInfo;
    },
    async repullVMImage() {
      emitSnapshot(withoutActiveOp(snapshot));
    },
    async cancelOperation() {
      const next = withoutActiveOp({
        ...snapshot,
        status: {
          ...snapshot.status,
          state: snapshot.setup_complete ? 'stopped' : 'not_installed',
        },
      });
      emitSnapshot(next);
      for (const handler of subscribers) {
        handler.onProgress(null);
      }
      return true;
    },
    async getPreferences() {
      return prefs;
    },
    async setPreferences(nextPrefs) {
      prefs = nextPrefs;
      return prefs;
    },
    async showSettings() {
      return undefined;
    },
    async showOnboarding() {
      return undefined;
    },
    async hide() {
      return undefined;
    },
    async resizePopover() {
      return undefined;
    },
    async quit() {
      return undefined;
    },
    async stopAndQuit() {
      return undefined;
    },
    async checkForUpdate() {
      return updates.desktop;
    },
    async checkAllUpdates() {
      return updates;
    },
    async applyClusterUpdates() {
      updates = MOCK_UPDATES_NONE;
      return {
        runtime_updated: true,
        core_updated: true,
        core: {
          updated: true,
          current_commit: 'a1b2c3d4e5f6',
          latest_commit: 'e4f5a6b7c8d9',
        },
      };
    },
    async updateDesktopApp() {
      return false;
    },
    async clearSelfUpdateError() {
      const { last_self_update_error: _err, ...rest } = snapshot;
      snapshot = rest;
    },
    async openURL() {
      return undefined;
    },
    async openLogFolder() {
      return undefined;
    },
    async buildDiagnostics() {
      return MOCK_DIAGNOSTICS_REPORT;
    },
    subscribe(handlers) {
      subscribers.add(handlers);
      return () => {
        subscribers.delete(handlers);
      };
    },
  };
}
