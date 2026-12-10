import type {
  DesktopBridge,
  DesktopPrefs,
  ProgressEvent,
  ResourceProfile,
  VMState,
  VMStatus,
  VersionInfo,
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
  if (!isRecord(value) || typeof value.stage !== 'string' || typeof value.percent !== 'number') {
    return null;
  }
  const result: {
    stage: string;
    percent: number;
    downloaded?: number;
    total?: number;
    message?: string;
  } = {
    stage: value.stage,
    percent: Math.max(0, Math.min(100, value.percent)),
  };
  if (typeof value.downloaded === 'number') result.downloaded = value.downloaded;
  if (typeof value.total === 'number') result.total = value.total;
  if (typeof value.message === 'string') result.message = value.message;
  return result;
}

export function parseResourceProfile(value: unknown): ResourceProfile | null {
  if (value === 'standard' || value === 'compact') {
    return value;
  }
  if (isRecord(value) && (value.profile === 'standard' || value.profile === 'compact')) {
    return value.profile;
  }
  return null;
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

export function parseDesktopPrefs(value: unknown): DesktopPrefs {
  if (!isRecord(value)) {
    return { launch_at_login: false, auto_start_vm: false };
  }
  return {
    launch_at_login: value.launch_at_login === true,
    auto_start_vm: value.auto_start_vm === true,
  };
}

interface WailsRuntimeLike {
  Call?: {
    ByName?: (method: string, ...args: unknown[]) => Promise<unknown>;
  };
  Events?: {
    On?: (name: string, callback: (event: { data?: unknown }) => void) => () => void;
  };
}

function getWailsRuntime(): WailsRuntimeLike | null {
  const globalObj: unknown = globalThis;
  if (!isRecord(globalObj) || !isRecord(globalObj.wails)) {
    return null;
  }
  return globalObj.wails as WailsRuntimeLike;
}

async function callBackend(method: string, ...args: unknown[]): Promise<unknown> {
  const runtime = getWailsRuntime();
  if (!runtime?.Call?.ByName) {
    throw new Error('Desktop backend is not connected');
  }
  return runtime.Call.ByName(`main.DesktopService.${method}`, ...args);
}

export const defaultDesktopBridge: DesktopBridge = {
  async getStatus() {
    const runtime = getWailsRuntime();
    if (!runtime?.Call?.ByName) {
      return { state: 'stopped', cpus: 4, memory_gib: 10, disk_gib: 30 };
    }
    const raw = await callBackend('Status');
    return parseVMStatus(raw);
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
  async getVersionInfo() {
    const runtime = getWailsRuntime();
    if (!runtime?.Call?.ByName) {
      return { desktop_version: 'dev', vm_version: 'dev' };
    }
    const raw = await callBackend('VersionInfo');
    return parseVersionInfo(raw);
  },
  async repullVMImage() {
    await callBackend('RepullVMImage');
  },
  async getPreferences() {
    const runtime = getWailsRuntime();
    if (!runtime?.Call?.ByName) {
      return { launch_at_login: false, auto_start_vm: false };
    }
    const raw = await callBackend('GetPreferences');
    return parseDesktopPrefs(raw);
  },
  async setPreferences(prefs: DesktopPrefs) {
    const runtime = getWailsRuntime();
    if (!runtime?.Call?.ByName) {
      return prefs;
    }
    const raw = await callBackend('SetPreferences', prefs);
    return parseDesktopPrefs(raw);
  },
  async quit() {
    await callBackend('Quit');
  },
  subscribe(handlers) {
    const runtime = getWailsRuntime();
    const on = runtime?.Events?.On;
    if (!on) {
      return () => undefined;
    }
    const offStatus = on('vm:status', (ev) => {
      handlers.onStatus(parseVMStatus(ev.data));
    });
    const offProgress = on('vm:progress', (ev) => {
      if (ev.data == null) {
        handlers.onProgress(null);
        return;
      }
      const parsed = parseProgressEvent(ev.data);
      if (parsed) {
        handlers.onProgress(parsed);
      }
    });
    const offProfile = on('vm:profile', (ev) => {
      const parsed = parseResourceProfile(ev.data);
      if (parsed) {
        handlers.onProfile(parsed);
      }
    });
    return () => {
      offStatus();
      offProgress();
      offProfile();
    };
  },
};
