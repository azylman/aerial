import { create } from 'zustand';
import { createApiClient, type SetupApiClient } from '../api/client';
import type { DiscordChannelInfo, StatusResponse } from '../api/schemas';

export type WizardStepId = 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8;
export type ActiveView = 'hub' | 'step';
export type NavigationDirection = 'forward' | 'backward';
export type ThemeMode = 'dark' | 'light';
export type BannerVariant = 'success' | 'info' | 'error';
export type WebhookProvider = 'tailscale' | 'cloudflared';

export interface BannerState {
  variant: BannerVariant;
  message: string;
}

export type WizardView =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready' };

export interface WizardStepMeta {
  id: WizardStepId;
  label: string;
  shortLabel: string;
}

export interface TopNavStep {
  displayIndex: number;
  targetStep: WizardStepId;
  matchSteps: readonly WizardStepId[];
  label: string;
  shortLabel: string;
}

export const WIZARD_STEPS: readonly WizardStepMeta[] = [
  { id: 1, label: 'Welcome', shortLabel: 'Welcome' },
  { id: 2, label: 'Discord Bot', shortLabel: 'Discord' },
  { id: 3, label: 'Config Repository', shortLabel: 'Repo' },
  { id: 4, label: 'AI Engines', shortLabel: 'Engines' },
  { id: 5, label: 'Public Webhooks', shortLabel: 'Webhooks' },
  { id: 6, label: 'Add-ons', shortLabel: 'Add-ons' },
  { id: 7, label: 'Configure Add-ons', shortLabel: 'Configure' },
  { id: 8, label: 'Ready', shortLabel: 'Ready' },
] as const;

export const TOP_NAV_STEPS: readonly TopNavStep[] = [
  { displayIndex: 1, targetStep: 1, matchSteps: [1], label: 'Welcome', shortLabel: 'Welcome' },
  { displayIndex: 2, targetStep: 2, matchSteps: [2], label: 'Discord Bot', shortLabel: 'Discord' },
  { displayIndex: 3, targetStep: 3, matchSteps: [3], label: 'Config Repository', shortLabel: 'Repo' },
  { displayIndex: 4, targetStep: 4, matchSteps: [4], label: 'AI Engines', shortLabel: 'Engines' },
  { displayIndex: 5, targetStep: 5, matchSteps: [5], label: 'Public Webhooks', shortLabel: 'Webhooks' },
  { displayIndex: 6, targetStep: 6, matchSteps: [6, 7], label: 'Connect Apps', shortLabel: 'Apps' },
  { displayIndex: 7, targetStep: 8, matchSteps: [8], label: 'Ready', shortLabel: 'Ready' },
] as const;

const ASSISTANT_NAME_KEY = 'aerial-setup-assistant-name';
const AVATAR_URL_KEY = 'aerial-setup-avatar-url';
const TIMEZONE_KEY = 'aerial-setup-timezone';
const DISCORD_CHANNEL_ID_KEY = 'aerial-setup-discord-channel-id';
const DISCORD_CHANNEL_NAME_KEY = 'aerial-setup-discord-channel-name';
const FUNNEL_SKIPPED_KEY = 'aerial-setup-funnel-skipped';
const WEBHOOK_PROVIDER_KEY = 'aerial-setup-webhook-provider';
const SELECTED_ADDONS_KEY = 'aerial-setup-selected-addons';
const ADDON_QUEUE_INDEX_KEY = 'aerial-setup-addon-queue-index';
const SAVED_ADDONS_KEY = 'aerial-setup-saved-addons';
const ADDON_DRAFTS_KEY = 'aerial-setup-addon-drafts';
const CLUSTER_ID_KEY = 'aerial-setup-cluster-id';
const THEME_STORAGE_KEY = 'aerial-theme';
const DISCORD_SNOWFLAKE_RE = /^\d{17,20}$/;

export function detectDefaultTimezone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'America/Los_Angeles';
}

const ENGINE_SECRET_KEYS = [
  'GEMINI_HARNESS_API_KEY',
  'ANTIGRAVITY_OAUTH_TOKEN',
  'CLAUDE_CODE_OAUTH_TOKEN',
  'CODEX_AUTH_JSON',
  'MUSE_AUTH_JSON',
] as const;

const ADDON_SECRET_KEYS = [
  'GOOGLE_OAUTH_CLIENT_SECRET',
  'X_OAUTH_CLIENT_SECRET',
  'HA_TOKEN',
  'CLOUDFLARE_MCP_TOKEN',
] as const;

export function parseStepFromSearch(search: string): WizardStepId | null {
  const params = new URLSearchParams(search);
  const raw = params.get('step');
  if (!raw) return null;
  const num = Number.parseInt(raw, 10);
  if (num >= 1 && num <= 8) {
    return num as WizardStepId;
  }
  return null;
}

export function syncStepQueryParam(step: WizardStepId, opts?: { push?: boolean }): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  const nextStepStr = String(step);
  const changed = url.searchParams.get('step') !== nextStepStr;
  url.searchParams.set('step', nextStepStr);
  const nextUrl = `${url.pathname}${url.search}${url.hash}`;
  if (opts?.push && changed) {
    window.history.pushState({ step }, '', nextUrl);
  } else {
    window.history.replaceState({ step }, '', nextUrl);
  }
}

export function clearStepQueryParam(opts?: { push?: boolean }): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  if (!url.searchParams.has('step')) return;
  url.searchParams.delete('step');
  const nextUrl = `${url.pathname}${url.search}${url.hash}`;
  if (opts?.push) {
    window.history.pushState({ view: 'hub' }, '', nextUrl);
  } else {
    window.history.replaceState({ view: 'hub' }, '', nextUrl);
  }
}

export function canNavigateToStep(
  targetStep: WizardStepId,
  completedSteps: Record<WizardStepId, boolean>,
  mode?: string,
  currentStep?: WizardStepId,
): boolean {
  if (mode === 'day2') return true;
  if (completedSteps[targetStep]) return true;
  if (currentStep !== undefined && targetStep === currentStep) return true;
  if (targetStep <= 2) return true;
  if (targetStep === 3) return Boolean(completedSteps[2]);
  return Boolean(completedSteps[2] && completedSteps[3]);
}

export function deriveCompletedSteps(status: StatusResponse | null): Record<WizardStepId, boolean> {
  if (!status) {
    return { 1: false, 2: false, 3: false, 4: false, 5: false, 6: false, 7: false, 8: false };
  }
  const keys = status.configured_keys ?? {};
  const discordDone = Boolean(keys['DISCORD_BOT_TOKEN'] || status.discord_bot);
  const repoDone = Boolean(
    status.mode === 'day2' || status.mode_info?.has_git_repository || keys['GITHUB_APP_PRIVATE_KEY'],
  );
  const enginesDone = ENGINE_SECRET_KEYS.some((k) => Boolean(keys[k]));
  const funnelDone = Boolean(keys['TAILSCALE_AUTHKEY'] || keys['CLOUDFLARED_TUNNEL_TOKEN']);
  const addonsDone = ADDON_SECRET_KEYS.some((k) => Boolean(keys[k]));
  const welcomeDone = discordDone || repoDone;
  const readyDone = discordDone && repoDone && enginesDone;

  return {
    1: welcomeDone,
    2: discordDone,
    3: repoDone,
    4: enginesDone,
    5: funnelDone,
    6: addonsDone,
    7: addonsDone,
    8: readyDone,
  };
}

export function computeInitialStep(
  status: StatusResponse,
  explicitStep: WizardStepId | null,
): WizardStepId {
  if (explicitStep !== null) return explicitStep;
  const completed = deriveCompletedSteps(status);
  const funnelSkipped = safeLocalStorageGet(FUNNEL_SKIPPED_KEY) === '1';
  const ordered: readonly WizardStepId[] = [1, 2, 3, 4, 5, 6, 7, 8];
  for (const step of ordered) {
    if (step === 5 && (funnelSkipped || completed[6] || (status.mode === 'day2' && completed[8]))) {
      continue;
    }
    if (!completed[step]) return step;
  }
  return 8;
}

export function safeLocalStorageGet(key: string): string | null {
  try {
    return typeof window !== 'undefined' ? window.localStorage.getItem(key) : null;
  } catch {
    return null;
  }
}

export function safeLocalStorageSet(key: string, value: string): void {
  try {
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(key, value);
    }
  } catch {
    // Ignore storage quota or disabled storage errors
  }
}

export function safeLocalStorageRemove(key: string): void {
  try {
    window.localStorage.removeItem(key);
  } catch {
    // Ignore storage errors
  }
}

function clearWizardLocalStorage(): void {
  try {
    if (typeof window === 'undefined') return;
    const keysToRemove: string[] = [];
    for (let i = 0; i < window.localStorage.length; i += 1) {
      const key = window.localStorage.key(i);
      if (key && key.startsWith('aerial-setup-')) {
        keysToRemove.push(key);
      }
    }
    for (const key of keysToRemove) {
      safeLocalStorageRemove(key);
    }
  } catch {
    // Ignore storage errors
  }
}

export function readStoredWebhookProvider(): WebhookProvider | null {
  const raw = safeLocalStorageGet(WEBHOOK_PROVIDER_KEY);
  return raw === 'tailscale' || raw === 'cloudflared' ? raw : null;
}

export function resolveActiveWebhookProvider(
  status: StatusResponse | null,
  preferredProvider: WebhookProvider | null,
): WebhookProvider | null {
  const hasTailscale = Boolean(
    status?.configured_keys?.['TAILSCALE_AUTHKEY'] || status?.funnel_fqdn?.trim(),
  );
  const hasCloudflared = Boolean(status?.configured_keys?.['CLOUDFLARED_TUNNEL_TOKEN']);
  if (hasCloudflared && hasTailscale) {
    return preferredProvider === 'tailscale' ? 'tailscale' : 'cloudflared';
  }
  if (hasCloudflared) return 'cloudflared';
  if (hasTailscale) return 'tailscale';
  return null;
}

export function readStoredSelectedAddons(): string[] {
  const raw = safeLocalStorageGet(SELECTED_ADDONS_KEY);
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((item): item is string => typeof item === 'string' && item.trim().length > 0);
  } catch {
    return [];
  }
}

export function readStoredQueueIndex(): number {
  const raw = safeLocalStorageGet(ADDON_QUEUE_INDEX_KEY);
  if (!raw) return 0;
  const parsed = Number.parseInt(raw, 10);
  return Number.isInteger(parsed) && parsed >= 0 ? parsed : 0;
}

export function readStoredSavedAddons(): Record<string, boolean> {
  const raw = safeLocalStorageGet(SAVED_ADDONS_KEY);
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, boolean> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (v === true && k.trim().length > 0) {
        out[k] = true;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export interface GoogleAddonDraft {
  clientId: string;
  primaryEmail: string;
  assistantEmail: string;
  enableGmail: boolean;
  enableCalendar: boolean;
}

export interface BlueskyAccountNonSecretDraft {
  id: number;
  alias: string;
  handle: string;
  requireApproval: boolean;
  watchEvents: boolean;
}

export interface BlueskyAddonDraft {
  accounts: BlueskyAccountNonSecretDraft[];
}

export interface XAccountNonSecretDraft {
  id: number;
  alias: string;
  scopes: string;
  watchEvents: boolean;
}

export interface XAddonDraft {
  clientId: string;
  callbackBaseUrl: string;
  accounts: XAccountNonSecretDraft[];
}

export interface TwilioAddonDraft {
  accountSid: string;
  fromNumber: string;
  webhookBaseUrl: string;
  smsAllowlist: string;
}

export interface AddonFormDrafts {
  google?: GoogleAddonDraft;
  bluesky?: BlueskyAddonDraft;
  x?: XAddonDraft;
  twilio?: TwilioAddonDraft;
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function strField(rec: Record<string, unknown>, key: string, fallback = ''): string {
  const v = rec[key];
  return typeof v === 'string' ? v : fallback;
}

function boolField(rec: Record<string, unknown>, key: string, fallback: boolean): boolean {
  const v = rec[key];
  return typeof v === 'boolean' ? v : fallback;
}

export function readStoredAddonDrafts(): AddonFormDrafts {
  const raw = safeLocalStorageGet(ADDON_DRAFTS_KEY);
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!isPlainRecord(parsed)) return {};
    const out: AddonFormDrafts = {};

    const google = parsed['google'];
    if (isPlainRecord(google)) {
      out.google = {
        clientId: strField(google, 'clientId'),
        primaryEmail: strField(google, 'primaryEmail'),
        assistantEmail: strField(google, 'assistantEmail'),
        enableGmail: boolField(google, 'enableGmail', true),
        enableCalendar: boolField(google, 'enableCalendar', true),
      };
    }

    const bluesky = parsed['bluesky'];
    if (isPlainRecord(bluesky) && Array.isArray(bluesky['accounts'])) {
      const accounts: BlueskyAccountNonSecretDraft[] = [];
      for (const item of bluesky['accounts']) {
        if (!isPlainRecord(item)) continue;
        const id = item['id'];
        if (typeof id !== 'number' || !Number.isInteger(id) || id < 1) continue;
        accounts.push({
          id,
          alias: strField(item, 'alias'),
          handle: strField(item, 'handle'),
          requireApproval: boolField(item, 'requireApproval', true),
          watchEvents: boolField(item, 'watchEvents', false),
        });
      }
      if (accounts.length > 0) {
        out.bluesky = { accounts };
      }
    }

    const x = parsed['x'];
    if (isPlainRecord(x)) {
      const accounts: XAccountNonSecretDraft[] = [];
      if (Array.isArray(x['accounts'])) {
        for (const item of x['accounts']) {
          if (!isPlainRecord(item)) continue;
          const id = item['id'];
          if (typeof id !== 'number' || !Number.isInteger(id) || id < 1) continue;
          accounts.push({
            id,
            alias: strField(item, 'alias'),
            scopes: strField(item, 'scopes', 'tweet.read,users.read,offline.access'),
            watchEvents: boolField(item, 'watchEvents', false),
          });
        }
      }
      out.x = {
        clientId: strField(x, 'clientId'),
        callbackBaseUrl: strField(x, 'callbackBaseUrl'),
        accounts,
      };
    }

    const twilio = parsed['twilio'];
    if (isPlainRecord(twilio)) {
      out.twilio = {
        accountSid: strField(twilio, 'accountSid'),
        fromNumber: strField(twilio, 'fromNumber'),
        webhookBaseUrl: strField(twilio, 'webhookBaseUrl'),
        smsAllowlist: strField(twilio, 'smsAllowlist'),
      };
    }

    return out;
  } catch {
    return {};
  }
}

function readInitialTheme(): ThemeMode {
  if (typeof document !== 'undefined' && document.documentElement.dataset['theme'] === 'light') {
    return 'light';
  }
  return 'dark';
}

function applyThemeToDocument(theme: ThemeMode): void {
  if (typeof document === 'undefined') return;
  document.documentElement.dataset['theme'] = theme;
  document.documentElement.style.colorScheme = theme;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', theme === 'light' ? '#ebe5da' : '#211c30');
  }
  try {
    document.cookie = `theme=${theme}; path=/; max-age=31536000; samesite=lax`;
  } catch {
    // Ignore cookie errors in restricted contexts
  }
  safeLocalStorageSet(THEME_STORAGE_KEY, theme);
}

export interface WizardState {
  view: WizardView;
  activeView: ActiveView;
  status: StatusResponse | null;
  currentStep: WizardStepId;
  navigationDirection: NavigationDirection;
  completedSteps: Record<WizardStepId, boolean>;
  assistantName: string;
  avatarUrl: string | null;
  timezone: string;
  discordChannelId: string;
  discordChannelName: string;
  selectedAddons: string[];
  addonQueueIndex: number;
  savedAddons: Record<string, boolean>;
  addonDrafts: AddonFormDrafts;
  funnelPrSkipped: boolean;
  webhookProvider: WebhookProvider | null;
  theme: ThemeMode;
  banner: BannerState | null;
  apiClient: SetupApiClient;
  hydrate: (opts?: { respectQueryStep?: boolean }) => Promise<void>;
  refreshStatus: () => Promise<void>;
  setStep: (step: WizardStepId) => void;
  openHub: () => void;
  openStepFromHub: (step: WizardStepId) => void;
  setAssistantName: (name: string) => void;
  setAvatarUrl: (url: string | null) => void;
  setTimezone: (timezone: string) => void;
  setDiscordChannelId: (channelId: string) => void;
  setDiscordChannelName: (name: string) => void;
  setDiscordChannel: (channel: DiscordChannelInfo) => void;
  setSelectedAddons: (addons: string[]) => void;
  setAddonQueueIndex: (index: number) => void;
  markAddonSaved: (addon: string) => void;
  setAddonDraft: <K extends keyof AddonFormDrafts>(addon: K, draft: AddonFormDrafts[K]) => void;
  setFunnelFqdn: (fqdn: string) => void;
  setFunnelPrSkipped: (skipped: boolean) => void;
  setWebhookProvider: (provider: WebhookProvider | null) => void;
  markFunnelSkipped: () => void;
  toggleTheme: () => void;
  setBanner: (banner: BannerState | null) => void;
  setApiClient: (client: SetupApiClient) => void;
}

function isExtraAddonSecretKey(key: string): boolean {
  return key === 'TWILIO_AUTH_TOKEN' || (key.startsWith('BSKY_') && key.endsWith('_APP_PASSWORD'));
}

export const useWizardStore = create<WizardState>()((set, get) => {
  const defaultClient = createApiClient();

  return {
    view: { kind: 'loading' },
    activeView: 'step',
    status: null,
    currentStep: 1,
    navigationDirection: 'forward',
    completedSteps: deriveCompletedSteps(null),
    assistantName: safeLocalStorageGet(ASSISTANT_NAME_KEY)?.trim() || 'Aerial',
    avatarUrl: safeLocalStorageGet(AVATAR_URL_KEY),
    timezone: safeLocalStorageGet(TIMEZONE_KEY)?.trim() || detectDefaultTimezone(),
    discordChannelId: safeLocalStorageGet(DISCORD_CHANNEL_ID_KEY)?.trim() || '',
    discordChannelName: safeLocalStorageGet(DISCORD_CHANNEL_NAME_KEY)?.trim() || '',
    selectedAddons: readStoredSelectedAddons(),
    addonQueueIndex: readStoredQueueIndex(),
    savedAddons: readStoredSavedAddons(),
    addonDrafts: readStoredAddonDrafts(),
    funnelPrSkipped: false,
    webhookProvider: readStoredWebhookProvider(),
    theme: readInitialTheme(),
    banner: null,
    apiClient: defaultClient,

    async hydrate(opts = { respectQueryStep: true }): Promise<void> {
      set({ view: { kind: 'loading' } });
      try {
        const status = await get().apiClient.getStatus();

        const incomingClusterId = status.cluster_id?.trim() ?? '';
        const storedClusterId = safeLocalStorageGet(CLUSTER_ID_KEY)?.trim() ?? '';
        if (incomingClusterId && storedClusterId !== incomingClusterId) {
          clearWizardLocalStorage();
          set({
            assistantName: 'Aerial',
            avatarUrl: null,
            timezone: detectDefaultTimezone(),
            discordChannelId: '',
            discordChannelName: '',
            selectedAddons: [],
            addonQueueIndex: 0,
            savedAddons: {},
            addonDrafts: {},
            webhookProvider: null,
          });
        }
        if (incomingClusterId) {
          safeLocalStorageSet(CLUSTER_ID_KEY, incomingClusterId);
        }

        const completedSteps = deriveCompletedSteps(status);
        const explicitStep =
          opts.respectQueryStep && typeof window !== 'undefined'
            ? parseStepFromSearch(window.location.search)
            : null;
        const nextStep = computeInitialStep(status, explicitStep);

        const storedName = safeLocalStorageGet(ASSISTANT_NAME_KEY)?.trim();
        const assistantName = storedName || status.discord_bot?.suggested_name?.trim() || 'Aerial';
        const avatarUrl = status.discord_bot?.avatar_url?.trim() || safeLocalStorageGet(AVATAR_URL_KEY) || null;
        if (avatarUrl) {
          safeLocalStorageSet(AVATAR_URL_KEY, avatarUrl);
        }

        let discordChannelId = get().discordChannelId.trim();
        let discordChannelName = get().discordChannelName.trim();
        if (!discordChannelId && status.discord_channel?.id) {
          const serverChannelId = status.discord_channel.id.trim();
          if (serverChannelId) {
            discordChannelId = serverChannelId;
            safeLocalStorageSet(DISCORD_CHANNEL_ID_KEY, discordChannelId);
            const serverChannelName = status.discord_channel.name.trim().replace(/^#+/, '');
            if (serverChannelName) {
              discordChannelName = serverChannelName;
              safeLocalStorageSet(DISCORD_CHANNEL_NAME_KEY, discordChannelName);
            }
          }
        }

        const shouldOpenHub = status.mode === 'day2' && explicitStep === null;
        if (!shouldOpenHub) {
          syncStepQueryParam(nextStep);
        }
        set({
          view: { kind: 'ready' },
          activeView: shouldOpenHub ? 'hub' : 'step',
          status,
          completedSteps,
          currentStep: nextStep,
          assistantName,
          avatarUrl,
          discordChannelId,
          discordChannelName,
        });

        const currentChannelId = get().discordChannelId.trim();
        const currentChannelName = get().discordChannelName.trim();
        const discordConfigured = Boolean(
          status.configured_keys?.['DISCORD_BOT_TOKEN'] || status.discord_bot,
        );
        if (discordConfigured && DISCORD_SNOWFLAKE_RE.test(currentChannelId) && !currentChannelName) {
          void get()
            .apiClient.resolveDiscordChannel(currentChannelId)
            .then((info) => {
              if (get().discordChannelId.trim() === currentChannelId && info.name.trim()) {
                get().setDiscordChannel({
                  id: info.id || currentChannelId,
                  name: info.name,
                  ...(info.guild_id ? { guild_id: info.guild_id } : {}),
                  ...(info.guild_name ? { guild_name: info.guild_name } : {}),
                });
              }
            })
            .catch(() => {
              // Best-effort channel resolution should never fail hydration
            });
        }
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : 'Unable to reach Setup Wizard API';
        set({ view: { kind: 'error', message } });
      }
    },

    async refreshStatus(): Promise<void> {
      try {
        const incoming = await get().apiClient.getStatus();
        const prevStatus = get().status;

        // Preserve extra add-on keys omitted by /api/status when already set optimistically in-session.
        const serverKeys = incoming.configured_keys;
        let mergedKeys: Record<string, boolean> | undefined = serverKeys
          ? { ...serverKeys }
          : undefined;
        if (prevStatus?.configured_keys) {
          for (const [key, val] of Object.entries(prevStatus.configured_keys)) {
            if (val && isExtraAddonSecretKey(key) && !(serverKeys && key in serverKeys)) {
              mergedKeys = mergedKeys ?? {};
              mergedKeys[key] = true;
            }
          }
        }

        // Preserve a known funnel_fqdn when /api/status omits it (e.g. transient lookup error or race);
        // any non-empty server funnel_fqdn replaces stale values immediately.
        const resolvedFqdn = incoming.funnel_fqdn?.trim() || prevStatus?.funnel_fqdn?.trim();

        const status: StatusResponse = {
          ...incoming,
          ...(mergedKeys !== undefined ? { configured_keys: mergedKeys } : {}),
        };
        if (resolvedFqdn) {
          status.funnel_fqdn = resolvedFqdn;
        }

        const completedSteps = deriveCompletedSteps(status);
        let discordChannelId = get().discordChannelId.trim();
        let discordChannelName = get().discordChannelName.trim();
        if (!discordChannelId && status.discord_channel?.id) {
          const serverChannelId = status.discord_channel.id.trim();
          if (serverChannelId) {
            discordChannelId = serverChannelId;
            safeLocalStorageSet(DISCORD_CHANNEL_ID_KEY, discordChannelId);
          }
        }
        if (!discordChannelName && status.discord_channel?.name) {
          const serverChannelName = status.discord_channel.name.trim().replace(/^#+/, '');
          if (serverChannelName) {
            discordChannelName = serverChannelName;
            safeLocalStorageSet(DISCORD_CHANNEL_NAME_KEY, discordChannelName);
          }
        }
        set({
          status,
          completedSteps,
          discordChannelId,
          discordChannelName,
        });
      } catch {
        // Swallow errors silently so background refresh never breaks the finish screen
      }
    },

    setStep(step: WizardStepId): void {
      const prevStep = get().currentStep;
      const prevView = get().activeView;
      const changed = step !== prevStep || prevView !== 'step';
      syncStepQueryParam(step, { push: changed });
      if (changed) {
        set({
          activeView: 'step',
          currentStep: step,
          navigationDirection: prevView === 'step' && step < prevStep ? 'backward' : 'forward',
          banner: null,
        });
      } else {
        set({ activeView: 'step', currentStep: step });
      }
    },

    openHub(): void {
      clearStepQueryParam({ push: true });
      set({
        activeView: 'hub',
        navigationDirection: 'backward',
        banner: null,
      });
    },

    openStepFromHub(step: WizardStepId): void {
      syncStepQueryParam(step, { push: true });
      set({
        activeView: 'step',
        currentStep: step,
        navigationDirection: 'forward',
        banner: null,
      });
    },

    setAssistantName(name: string): void {
      const cleaned = name.trim() || 'Aerial';
      safeLocalStorageSet(ASSISTANT_NAME_KEY, cleaned);
      set({ assistantName: cleaned });
    },

    setAvatarUrl(url: string | null): void {
      const cleaned = url?.trim() || null;
      if (cleaned) {
        safeLocalStorageSet(AVATAR_URL_KEY, cleaned);
      }
      set({ avatarUrl: cleaned });
    },

    setTimezone(timezone: string): void {
      const cleaned = timezone.trim();
      if (cleaned) {
        safeLocalStorageSet(TIMEZONE_KEY, cleaned);
      }
      set({ timezone });
    },

    setDiscordChannelId(channelId: string): void {
      const cleaned = channelId.trim();
      const prevCleaned = get().discordChannelId.trim();
      if (cleaned) {
        safeLocalStorageSet(DISCORD_CHANNEL_ID_KEY, cleaned);
      } else {
        safeLocalStorageRemove(DISCORD_CHANNEL_ID_KEY);
      }
      if (cleaned !== prevCleaned) {
        safeLocalStorageRemove(DISCORD_CHANNEL_NAME_KEY);
        set({ discordChannelId: channelId, discordChannelName: '' });
      } else {
        set({ discordChannelId: channelId });
      }
    },

    setDiscordChannelName(name: string): void {
      const cleaned = name.trim();
      if (cleaned) {
        safeLocalStorageSet(DISCORD_CHANNEL_NAME_KEY, cleaned);
      } else {
        safeLocalStorageRemove(DISCORD_CHANNEL_NAME_KEY);
      }
      set({ discordChannelName: cleaned });
    },

    setDiscordChannel(channel: DiscordChannelInfo): void {
      const id = channel.id.trim();
      const name = channel.name.trim().replace(/^#+/, '');
      const guildId = channel.guild_id?.trim() || undefined;
      const guildName = channel.guild_name?.trim() || undefined;
      if (id) {
        safeLocalStorageSet(DISCORD_CHANNEL_ID_KEY, id);
      }
      if (name) {
        safeLocalStorageSet(DISCORD_CHANNEL_NAME_KEY, name);
      }
      set((prev) => ({
        ...(id ? { discordChannelId: id } : {}),
        ...(name ? { discordChannelName: name } : {}),
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          discord_channel: {
            id,
            name,
            ...(guildId ? { guild_id: guildId } : {}),
            ...(guildName ? { guild_name: guildName } : {}),
          },
        },
      }));
    },

    setSelectedAddons(addons: string[]): void {
      const next = [...addons];
      if (next.length > 0) {
        safeLocalStorageSet(SELECTED_ADDONS_KEY, JSON.stringify(next));
        safeLocalStorageSet(ADDON_QUEUE_INDEX_KEY, '0');
      } else {
        safeLocalStorageRemove(SELECTED_ADDONS_KEY);
        safeLocalStorageRemove(ADDON_QUEUE_INDEX_KEY);
      }
      set({ selectedAddons: next, addonQueueIndex: 0 });
    },

    setAddonQueueIndex(index: number): void {
      const safe = Number.isInteger(index) && index >= 0 ? index : 0;
      safeLocalStorageSet(ADDON_QUEUE_INDEX_KEY, String(safe));
      set({ addonQueueIndex: safe });
    },

    markAddonSaved(addon: string): void {
      const cleaned = addon.trim();
      if (!cleaned) return;
      const next = { ...get().savedAddons, [cleaned]: true };
      safeLocalStorageSet(SAVED_ADDONS_KEY, JSON.stringify(next));
      set({ savedAddons: next });
    },

    setAddonDraft<K extends keyof AddonFormDrafts>(addon: K, draft: AddonFormDrafts[K]): void {
      const next: AddonFormDrafts = { ...get().addonDrafts };
      if (draft === undefined) {
        delete next[addon];
      } else {
        next[addon] = draft;
      }
      if (Object.keys(next).length > 0) {
        safeLocalStorageSet(ADDON_DRAFTS_KEY, JSON.stringify(next));
      } else {
        safeLocalStorageRemove(ADDON_DRAFTS_KEY);
      }
      set({ addonDrafts: next });
    },

    setFunnelFqdn(fqdn: string): void {
      const cleaned = fqdn.trim();
      if (!cleaned) return;
      set((prev) => {
        if (prev.status?.funnel_fqdn === cleaned) return prev;
        return {
          status: {
            ...(prev.status ?? { mode: 'first_boot' as const }),
            funnel_fqdn: cleaned,
          },
        };
      });
    },

    setFunnelPrSkipped(skipped: boolean): void {
      set({ funnelPrSkipped: skipped });
    },

    setWebhookProvider(provider: WebhookProvider | null): void {
      if (provider) {
        safeLocalStorageSet(WEBHOOK_PROVIDER_KEY, provider);
      } else {
        safeLocalStorageRemove(WEBHOOK_PROVIDER_KEY);
      }
      set({ webhookProvider: provider });
    },

    markFunnelSkipped(): void {
      safeLocalStorageSet(FUNNEL_SKIPPED_KEY, '1');
    },

    toggleTheme(): void {
      const next: ThemeMode = get().theme === 'dark' ? 'light' : 'dark';
      applyThemeToDocument(next);
      set({ theme: next });
    },

    setBanner(banner: BannerState | null): void {
      set({ banner });
    },

    setApiClient(client: SetupApiClient): void {
      set({ apiClient: client });
    },
  };
});
