export type VMState = 'not_installed' | 'stopped' | 'starting' | 'running' | 'error';

export type MemoryProfile = 'standard' | 'low_memory';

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
  readonly downloaded?: number;
  readonly total?: number;
  readonly message?: string;
}

export type LogsViewState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly lines: readonly string[] }
  | { readonly kind: 'error'; readonly message: string };

export interface DesktopBridge {
  getStatus: () => Promise<VMStatus>;
  start: () => Promise<void>;
  stop: () => Promise<void>;
  restart: () => Promise<void>;
  reset: () => Promise<void>;
  openSetupWizard: () => Promise<string>;
  openConsole: () => Promise<string>;
  getLogs: (lines: number) => Promise<readonly string[]>;
  setMemoryProfile: (profile: MemoryProfile) => Promise<void>;
  subscribe: (handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent | null) => void;
    onProfile: (profile: MemoryProfile) => void;
  }) => () => void;
}
