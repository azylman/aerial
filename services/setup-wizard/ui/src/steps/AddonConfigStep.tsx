import { Badge, Button, Card, Field, PasswordField, Progress, Spinner, Switch } from '@aerial/ui';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import {
  isRecord,
  type ConfigureAddonRequest,
  type ConfigureAddonResponse,
  type SocialAccountInput,
} from '../api/schemas';
import { ADDON_LOGOS, DEFAULT_ADDON_LOGO } from '../components/AddonIcons';
import { Disclosure } from '../components/Disclosure';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import { isAddonConfigured } from './AddonsPickerStep';

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';

const CARD_SHELL_CENTERED_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 text-center sm:rounded-[26px] sm:px-[38px] sm:pt-[50px] sm:pb-[38px]';

const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";

const STEP_INPUT_CLASS =
  'h-auto rounded-[10px] border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink';

const SECRET_GROUP_CLASS =
  'h-auto rounded-[10px] border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated text-ink focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/40';

const SECRET_INPUT_CLASS = 'px-[13px] py-[11px] text-[0.93rem] text-ink';

const HELP_STEPS_CLASS =
  'mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5 text-[0.85rem] text-[var(--ae-subtle-ink)]';

const CONFIGURED_BADGE_CLASS =
  "gap-[5px] border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-ok before:size-1.5 before:shrink-0 before:rounded-full before:bg-ok before:content-['']";

const BTN_PRIMARY_CLASS =
  'h-auto rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-94 hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]';

const BTN_SECONDARY_CLASS =
  'h-auto rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-5 py-2.5 text-[0.9rem] font-semibold text-ink hover:border-accent/60';

const BTN_SECONDARY_SM_CLASS =
  'h-auto rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-3.5 py-1.5 text-[0.8rem] font-semibold text-ink hover:border-accent/60';

const LINK_PRIMARY_SM_CLASS =
  'btn-primary inline-flex items-center justify-center gap-1.5 rounded-full border-[0.5px] border-accent/85 bg-accent px-3.5 py-1.5 text-[0.8rem] font-semibold text-canvas! no-underline! shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] transition-[opacity,box-shadow,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:opacity-94 hover:no-underline! active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100';

const LINK_SECONDARY_SM_CLASS =
  'inline-flex items-center justify-center gap-1.5 rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-3.5 py-1.5 text-[0.8rem] font-semibold text-ink! no-underline! transition-[border-color,opacity,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:border-accent/60 hover:no-underline! active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100';

const BTN_GHOST_CLASS =
  'h-auto rounded-full px-5 py-2.5 text-[0.9rem] font-semibold text-ink-muted hover:border-[var(--ae-hairline)] hover:bg-transparent hover:text-ink';

const SUBSTEP_BASE_CLASS =
  'inline-flex min-w-0 cursor-pointer appearance-none items-center gap-1.5 rounded-full border-[0.5px] px-2.5 py-[5px] text-[0.78rem] leading-[1.2] font-semibold transition-[background-color,border-color,color,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:border-accent/55 hover:text-ink active:not-disabled:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent motion-reduce:transition-none motion-reduce:active:scale-100';

const OAUTH_PANEL_CLASS =
  'flex flex-col gap-3 rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-4 py-3 text-[0.8125rem] text-[var(--ae-subtle-ink)]';

const SWITCH_GROUP_CLASS =
  'flex flex-col overflow-hidden rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] shadow-[var(--ae-card-highlight)]';

const SWITCH_ROW_CLASS =
  'flex cursor-pointer select-none items-center justify-between gap-3 px-3.5 py-[11px] font-normal';

const CALLBACK_PREVIEW_CLASS =
  'mt-2 flex flex-wrap items-center justify-between gap-2 rounded-lg border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-2.5 py-2';

const ACCOUNT_CARD_CLASS =
  'flex flex-col gap-3 rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] p-4';

interface BlueskyAccountDraft {
  id: number;
  alias: string;
  handle: string;
  appPassword: string;
  requireApproval: boolean;
  watchEvents: boolean;
}

interface XAccountDraft {
  id: number;
  alias: string;
  scopes: string;
  watchEvents: boolean;
}

type SubmitState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; response: ConfigureAddonResponse; message: string }
  | { kind: 'error'; message: string };

type GoogleAuthState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'waiting'; message: string }
  | { kind: 'ready'; authUrl: string }
  | { kind: 'error'; message: string };

const GOOGLE_AUTH_RETRY_INTERVAL_MS = 3_000;
const GOOGLE_AUTH_RETRY_TIMEOUT_MS = 90_000;
const GOOGLE_AUTH_WAITING_MESSAGE = 'Starting the Google connector…';
const GOOGLE_AUTH_TIMEOUT_MESSAGE =
  'Google Workspace is still starting up. Wait a moment and click Sign in with Google again.';

const ADDON_TITLES: Readonly<Record<string, string>> = {
  google: 'Google Workspace',
  bluesky: 'Bluesky',
  x: 'X (Twitter)',
  homeassistant: 'Home Assistant',
  cloudflare: 'Cloudflare',
  twilio: 'Twilio',
  custom: 'Add Your Own',
};

const ADDON_SHORT_TITLES: Readonly<Record<string, string>> = {
  google: 'Google',
  bluesky: 'Bluesky',
  x: 'X',
  homeassistant: 'Home Assistant',
  cloudflare: 'Cloudflare',
  twilio: 'Twilio',
  custom: 'Custom',
};

const SUBSTEP_CHECK_ICON = (
  <svg
    width="11"
    height="11"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const ADDON_SUBTITLES: Readonly<Record<string, string>> = {
  google: 'Connect Gmail and Google Calendar with optional proactive email & calendar monitoring.',
  homeassistant: 'Control lights, sensors, and automations via your local Home Assistant instance.',
  cloudflare: 'Manage DNS records, Workers, and Zero Trust tunnels through Cloudflare.',
  bluesky: 'Configure one or more Bluesky accounts with write approval gates and reply/mention/DM watches.',
  x: 'Register a single OAuth 2.0 callback URL in the X Developer Portal, then connect as many accounts as you need.',
  twilio: 'Make and receive phone calls and SMS messages with your Twilio phone number.',
  custom: 'Connect any other app or service by asking your assistant directly in Discord.',
};

const X_SCOPE_OPTIONS: ReadonlyArray<{
  id: string;
  label: string;
  scopes: readonly string[];
}> = [
  { id: 'read', label: 'Read posts & profile', scopes: ['tweet.read', 'users.read'] },
  { id: 'offline', label: 'Stay signed in', scopes: ['offline.access'] },
  { id: 'write', label: 'Publish posts', scopes: ['tweet.write'] },
  { id: 'dm', label: 'Direct messages', scopes: ['dm.read', 'dm.write'] },
];

function parseScopeSet(raw: string): Set<string> {
  return new Set(
    raw
      .split(',')
      .map((s) => s.trim())
      .filter((s) => s.length > 0),
  );
}

function toggleScopeOption(raw: string, optionScopes: readonly string[], enabled: boolean): string {
  const next = parseScopeSet(raw);
  for (const sc of optionScopes) {
    if (enabled) {
      next.add(sc);
    } else {
      next.delete(sc);
    }
  }
  return Array.from(next).join(',');
}

function toEnvSegment(alias: string): string {
  return alias
    .trim()
    .toUpperCase()
    .replace(/[^A-Z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '');
}

function setIfNonEmpty(target: Record<string, string>, key: string, value: string): void {
  const trimmed = value.trim();
  if (trimmed) target[key] = trimmed;
}

const CLOUDFLARE_PERMISSION_GROUPS = JSON.stringify([
  { key: 'dns', type: 'edit' },
  { key: 'workers_scripts', type: 'edit' },
  { key: 'zone', type: 'read' },
]);

function buildCloudflareTokenUrl(assistantName: string): string {
  const params = new URLSearchParams({
    permissionGroupKeys: CLOUDFLARE_PERMISSION_GROUPS,
    accountId: '*',
    zoneId: 'all',
    name: assistantName.trim() || 'Aerial',
  });
  return `https://dash.cloudflare.com/profile/api-tokens?${params.toString()}`;
}

function parseHttpsUrl(raw: string): URL | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'https:' || !parsed.host) return null;
    return parsed;
  } catch {
    return null;
  }
}

function buildXAuthorizeUrl(base: URL, alias: string): string {
  const basePath = base.pathname.replace(/\/+$/, '');
  return new URL(
    `${basePath}/oauth/x/${encodeURIComponent(alias)}/start?popup=1`,
    `https://${base.host}`,
  ).toString();
}

function validateBlueskyAliases(accounts: BlueskyAccountDraft[]): string | null {
  const seen = new Set<string>();
  for (const acct of accounts) {
    const alias = acct.alias.trim().toLowerCase();
    if (!alias) continue;
    const seg = toEnvSegment(alias);
    if (!seg) {
      return `Bluesky account nickname "${alias}" must include at least one letter or number.`;
    }
    if (seen.has(seg)) {
      return `Two Bluesky accounts normalize to the same nickname "${seg}". Use distinct account nicknames.`;
    }
    seen.add(seg);
  }
  return null;
}

const ADDON_PRIMARY_KEY: Readonly<Record<string, string>> = {
  google: 'GOOGLE_OAUTH_CLIENT_SECRET',
  bluesky: 'BSKY_MAIN_APP_PASSWORD',
  x: 'X_OAUTH_CLIENT_SECRET',
  homeassistant: 'HA_TOKEN',
  cloudflare: 'CLOUDFLARE_MCP_TOKEN',
  twilio: 'TWILIO_AUTH_TOKEN',
};

function optimisticConfiguredKeys(
  addon: string,
  req: ConfigureAddonRequest,
): Record<string, boolean> {
  const keys: Record<string, boolean> = {};
  if (req.secrets) {
    for (const k of Object.keys(req.secrets)) {
      keys[k] = true;
    }
  }
  const primaryKey = ADDON_PRIMARY_KEY[addon];
  if (primaryKey) {
    keys[primaryKey] = true;
  }
  return keys;
}

function findXOAuthProviderEntry(oauthStatus: unknown, alias: string): Record<string, unknown> | null {
  const normalizedAlias = alias.trim().toLowerCase();
  if (!isRecord(oauthStatus) || !normalizedAlias) return null;

  const rawProviders = oauthStatus['providers'];
  if (Array.isArray(rawProviders)) {
    const xEntries = rawProviders.filter(
      (item): item is Record<string, unknown> =>
        isRecord(item) &&
        typeof item['provider'] === 'string' &&
        item['provider'].trim().toLowerCase() === 'x',
    );
    const exactMatch = xEntries.find(
      (item) =>
        typeof item['account'] === 'string' &&
        item['account'].trim().toLowerCase() === normalizedAlias,
    );
    if (exactMatch) return exactMatch;
    if (xEntries.length === 1) {
      const only = xEntries[0]!;
      const acct = typeof only['account'] === 'string' ? only['account'].trim() : '';
      if (acct === '') return only;
    }
    return null;
  }

  const providers = isRecord(rawProviders) ? rawProviders : oauthStatus;
  const entry = providers['x'];
  if (!isRecord(entry)) return null;
  const accounts = entry['accounts'];
  if (isRecord(accounts)) {
    const direct = accounts[alias];
    if (isRecord(direct)) return direct;
    for (const [key, value] of Object.entries(accounts)) {
      if (key.trim().toLowerCase() === normalizedAlias && isRecord(value)) {
        return value;
      }
    }
    return null;
  }
  return entry;
}

export interface AddonProgressionState {
  currentAddon: string;
  isLastInQueue: boolean;
  submitStateKind: SubmitState['kind'];
  configuredKeys: Readonly<Record<string, boolean>>;
  googleClientId: string;
  googleClientSecret: string;
  googleOAuthConnected: boolean;
  googleWaiting?: boolean;
  bskyAccounts: readonly BlueskyAccountDraft[];
  xClientId: string;
  xClientSecret: string;
  validXCallbackBase: URL | null;
  xAccounts: readonly XAccountDraft[];
  activeXAccounts: readonly string[];
  hasUnconnectedXAccount: boolean;
  xSyncing?: boolean;
  haToken: string;
  cfToken: string;
  twilioAccountSid: string;
  twilioAuthToken: string;
  twilioFromNumber: string;
  funnelBaseUrl: string;
  twilioWebhookBaseUrl: string;
  twilioGeminiApiKey: string;
}

export function getAddonProgressionBlocker(state: AddonProgressionState): string | null {
  const skipLabel = state.isLastInQueue ? 'Skip to Finish' : 'Skip App';

  switch (state.currentAddon) {
    case 'google': {
      const hasClientId = state.googleClientId.trim() !== '';
      const hasClientSecret =
        state.googleClientSecret.trim() !== '' || Boolean(state.configuredKeys['GOOGLE_OAUTH_CLIENT_SECRET']);
      if (!hasClientId || !hasClientSecret) {
        return `Enter your Google OAuth Client ID and Client Secret to continue, or click ${skipLabel}.`;
      }
      if (!state.googleOAuthConnected) {
        if (state.googleWaiting) {
          return 'Waiting for the Google connector to finish starting…';
        }
        return `Sign in with Google above to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'bluesky': {
      if (state.bskyAccounts.length === 0) {
        return `Add at least one Bluesky account to continue, or click ${skipLabel}.`;
      }
      const aliasError = validateBlueskyAliases(state.bskyAccounts as BlueskyAccountDraft[]);
      if (aliasError) {
        return aliasError;
      }
      const hasIncompleteAccount = state.bskyAccounts.some((acct) => {
        const alias = acct.alias.trim();
        const handle = acct.handle.trim();
        const envSeg = toEnvSegment(alias);
        const hasPassword =
          acct.appPassword.trim() !== '' ||
          (envSeg !== '' && Boolean(state.configuredKeys[`BSKY_${envSeg}_APP_PASSWORD`]));
        return alias === '' || handle === '' || !hasPassword;
      });
      if (hasIncompleteAccount) {
        return `Fill in the nickname, handle, and app password for every Bluesky account to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'x': {
      if (state.submitStateKind === 'success') {
        if (state.xSyncing) {
          return 'Waiting for the X connector to finish syncing…';
        }
        if (state.hasUnconnectedXAccount) {
          return `Authorize all X accounts above to continue, or click ${skipLabel}.`;
        }
        return null;
      }
      const hasClientId = state.xClientId.trim() !== '';
      const hasClientSecret =
        state.xClientSecret.trim() !== '' || Boolean(state.configuredKeys['X_OAUTH_CLIENT_SECRET']);
      const hasAllAliases =
        state.activeXAccounts.length > 0 &&
        state.xAccounts.length > 0 &&
        state.xAccounts.every((acct) => acct.alias.trim() !== '');
      if (!hasClientId || !hasClientSecret || state.validXCallbackBase === null || !hasAllAliases) {
        return `Fill in your X OAuth credentials, callback URL, and account nicknames to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'homeassistant': {
      if (state.haToken.trim() === '' && !state.configuredKeys['HA_TOKEN']) {
        return `Enter your Home Assistant connection URL to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'cloudflare': {
      if (state.cfToken.trim() === '' && !state.configuredKeys['CLOUDFLARE_MCP_TOKEN']) {
        return `Enter your Cloudflare API token to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'twilio': {
      const hasSid = state.twilioAccountSid.trim() !== '';
      const hasAuthToken =
        state.twilioAuthToken.trim() !== '' || Boolean(state.configuredKeys['TWILIO_AUTH_TOKEN']);
      const hasFromNumber = state.twilioFromNumber.trim() !== '';
      const hasWebhookUrl = Boolean((state.funnelBaseUrl || state.twilioWebhookBaseUrl).trim());
      const hasGeminiKey =
        state.twilioGeminiApiKey.trim() !== '' || Boolean(state.configuredKeys['GEMINI_HARNESS_API_KEY']);
      if (!hasSid || !hasAuthToken || !hasFromNumber || !hasWebhookUrl || !hasGeminiKey) {
        return `Fill in all required Twilio fields to continue, or click ${skipLabel}.`;
      }
      return null;
    }

    case 'custom':
    default:
      return null;
  }
}

export function isXOAuthAccountRegistered(oauthStatus: unknown, alias: string): boolean {
  return findXOAuthProviderEntry(oauthStatus, alias) !== null;
}

export function isXOAuthAccountConnected(oauthStatus: unknown, alias: string): boolean {
  const entry = findXOAuthProviderEntry(oauthStatus, alias);
  return entry !== null && (entry['connected'] === true || entry['configured'] === true);
}

export default function AddonConfigStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const assistantName = useWizardStore((s) => s.assistantName);
  const timezone = useWizardStore((s) => s.timezone);
  const discordChannelId = useWizardStore((s) => s.discordChannelId);
  const selectedAddons = useWizardStore((s) => s.selectedAddons);
  const queueIndex = useWizardStore((s) => s.addonQueueIndex);
  const setQueueIndex = useWizardStore((s) => s.setAddonQueueIndex);
  const savedAddons = useWizardStore((s) => s.savedAddons);
  const markAddonSaved = useWizardStore((s) => s.markAddonSaved);
  const addonDrafts = useWizardStore((s) => s.addonDrafts);
  const setAddonDraft = useWizardStore((s) => s.setAddonDraft);
  const setStep = useWizardStore((s) => s.setStep);
  const refreshStatus = useWizardStore((s) => s.refreshStatus);

  const [submitState, setSubmitState] = useState<SubmitState>({ kind: 'idle' });
  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'error'>('idle');
  const [googleCopyState, setGoogleCopyState] = useState<'idle' | 'copied' | 'error'>('idle');
  const [xCopyState, setXCopyState] = useState<'idle' | 'copied' | 'error'>('idle');
  const [googleAuthEmail, setGoogleAuthEmail] = useState('');
  const [googleAuthState, setGoogleAuthState] = useState<GoogleAuthState>({ kind: 'idle' });
  const googleAuthTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const googleAuthAttemptRef = useRef(0);

  function cancelGoogleAuthRetry(): void {
    googleAuthAttemptRef.current += 1;
    if (googleAuthTimerRef.current !== null) {
      clearTimeout(googleAuthTimerRef.current);
      googleAuthTimerRef.current = null;
    }
  }

  const funnelBaseUrl = status?.funnel_fqdn?.trim()
    ? `https://${status.funnel_fqdn.trim()}`
    : '';

  // Google fields
  const [googleClientId, setGoogleClientId] = useState(() => addonDrafts.google?.clientId ?? '');
  const [googleClientSecret, setGoogleClientSecret] = useState('');
  const [primaryEmail, setPrimaryEmail] = useState(() => addonDrafts.google?.primaryEmail ?? '');
  const [assistantEmail, setAssistantEmail] = useState(() => addonDrafts.google?.assistantEmail ?? '');
  const [enableGmail, setEnableGmail] = useState(() => addonDrafts.google?.enableGmail ?? true);
  const [enableCalendar, setEnableCalendar] = useState(() => addonDrafts.google?.enableCalendar ?? true);
  const [googleFormDirty, setGoogleFormDirty] = useState(false);

  // Bluesky fields
  const [nextDraftId, setNextDraftId] = useState(() => {
    const allDraftAccountIds = [
      ...(addonDrafts.bluesky?.accounts ?? []).map((a) => a.id),
      ...(addonDrafts.x?.accounts ?? []).map((a) => a.id),
    ];
    return Math.max(2, ...allDraftAccountIds.map((id) => id + 1));
  });
  const [bskyAccounts, setBskyAccounts] = useState<BlueskyAccountDraft[]>(() =>
    addonDrafts.bluesky?.accounts && addonDrafts.bluesky.accounts.length > 0
      ? addonDrafts.bluesky.accounts.map((a) => ({ ...a, appPassword: '' }))
      : [{ id: 1, alias: 'main', handle: '', appPassword: '', requireApproval: true, watchEvents: false }],
  );

  // X fields
  const [xClientId, setXClientId] = useState(() => addonDrafts.x?.clientId ?? '');
  const [xClientSecret, setXClientSecret] = useState('');
  const [xCallbackBaseUrl, setXCallbackBaseUrl] = useState(
    () => addonDrafts.x?.callbackBaseUrl || funnelBaseUrl,
  );
  const [xCallbackTouched, setXCallbackTouched] = useState(false);
  const [xAccounts, setXAccounts] = useState<XAccountDraft[]>(() =>
    addonDrafts.x?.accounts && addonDrafts.x.accounts.length > 0
      ? addonDrafts.x.accounts.map((a) => ({ ...a }))
      : [{ id: 1, alias: 'main', scopes: 'tweet.read,users.read,offline.access', watchEvents: false }],
  );

  // Home Assistant fields
  const [haToken, setHaToken] = useState('');

  // Cloudflare fields
  const [cfToken, setCfToken] = useState('');

  // Twilio fields
  const [twilioAccountSid, setTwilioAccountSid] = useState(() => addonDrafts.twilio?.accountSid ?? '');
  const [twilioAuthToken, setTwilioAuthToken] = useState('');
  const [twilioFromNumber, setTwilioFromNumber] = useState(() => addonDrafts.twilio?.fromNumber ?? '');
  const [twilioWebhookBaseUrl, setTwilioWebhookBaseUrl] = useState(
    () => addonDrafts.twilio?.webhookBaseUrl || funnelBaseUrl,
  );
  const [twilioWebhookTouched, setTwilioWebhookTouched] = useState(false);
  const [twilioGeminiApiKey, setTwilioGeminiApiKey] = useState('');
  const [twilioSmsAllowlist, setTwilioSmsAllowlist] = useState(
    () => addonDrafts.twilio?.smsAllowlist ?? '',
  );

  const activeAddonForEffect = selectedAddons[Math.min(queueIndex, Math.max(selectedAddons.length - 1, 0))] ?? '';

  useEffect(() => {
    if (activeAddonForEffect !== 'google') return;
    setAddonDraft('google', {
      clientId: googleClientId,
      primaryEmail,
      assistantEmail,
      enableGmail,
      enableCalendar,
    });
  }, [
    activeAddonForEffect,
    googleClientId,
    primaryEmail,
    assistantEmail,
    enableGmail,
    enableCalendar,
    setAddonDraft,
  ]);

  useEffect(() => {
    if (activeAddonForEffect !== 'bluesky') return;
    setAddonDraft('bluesky', {
      accounts: bskyAccounts.map(({ id, alias, handle, requireApproval, watchEvents }) => ({
        id,
        alias,
        handle,
        requireApproval,
        watchEvents,
      })),
    });
  }, [activeAddonForEffect, bskyAccounts, setAddonDraft]);

  useEffect(() => {
    if (activeAddonForEffect !== 'x') return;
    setAddonDraft('x', {
      clientId: xClientId,
      callbackBaseUrl: xCallbackBaseUrl,
      accounts: xAccounts.map(({ id, alias, scopes, watchEvents }) => ({
        id,
        alias,
        scopes,
        watchEvents,
      })),
    });
  }, [activeAddonForEffect, xClientId, xCallbackBaseUrl, xAccounts, setAddonDraft]);

  useEffect(() => {
    if (activeAddonForEffect !== 'twilio') return;
    setAddonDraft('twilio', {
      accountSid: twilioAccountSid,
      fromNumber: twilioFromNumber,
      webhookBaseUrl: twilioWebhookBaseUrl,
      smsAllowlist: twilioSmsAllowlist,
    });
  }, [
    activeAddonForEffect,
    twilioAccountSid,
    twilioFromNumber,
    twilioWebhookBaseUrl,
    twilioSmsAllowlist,
    setAddonDraft,
  ]);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  useEffect(() => {
    if (funnelBaseUrl && !xCallbackTouched && xCallbackBaseUrl !== funnelBaseUrl) {
      setXCallbackBaseUrl(funnelBaseUrl);
    }
  }, [funnelBaseUrl, xCallbackTouched, xCallbackBaseUrl]);

  useEffect(() => {
    if (funnelBaseUrl && !twilioWebhookTouched && twilioWebhookBaseUrl !== funnelBaseUrl) {
      setTwilioWebhookBaseUrl(funnelBaseUrl);
    }
  }, [funnelBaseUrl, twilioWebhookTouched, twilioWebhookBaseUrl]);
  const googleOAuthConnected = Boolean(status?.google_oauth_connected);
  const prevGoogleOAuthConnectedRef = useRef(googleOAuthConnected);
  const googleCredentialsSaved =
    submitState.kind === 'success' || Boolean(status?.configured_keys?.['GOOGLE_OAUTH_CLIENT_SECRET']);
  const showGoogleAuthPanel =
    googleCredentialsSaved || (googleClientId.trim() !== '' && googleClientSecret.trim() !== '');

  useEffect(() => {
    return () => {
      cancelGoogleAuthRetry();
    };
  }, [activeAddonForEffect]);

  useEffect(() => {
    if (activeAddonForEffect !== 'google' || !googleCredentialsSaved || googleOAuthConnected) {
      return;
    }
    const handleFocus = () => {
      void refreshStatus();
    };
    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        void refreshStatus();
      }
    };
    window.addEventListener('focus', handleFocus);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      window.removeEventListener('focus', handleFocus);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [activeAddonForEffect, googleCredentialsSaved, googleOAuthConnected, refreshStatus]);

  const effectiveXCallbackBaseUrl = (funnelBaseUrl || xCallbackBaseUrl).trim().replace(/\/+$/, '');
  const validXCallbackBase = parseHttpsUrl(effectiveXCallbackBaseUrl);
  const xCallbackBaseTrimmed = effectiveXCallbackBaseUrl;
  const activeXAccounts = xAccounts
    .map((acct) => acct.alias.trim().toLowerCase())
    .filter((alias) => alias !== '');
  const xOAuthPanelVisible =
    activeAddonForEffect === 'x' &&
    submitState.kind === 'success' &&
    Boolean(validXCallbackBase) &&
    activeXAccounts.length > 0;
  const hasUnregisteredXAccount =
    xOAuthPanelVisible &&
    activeXAccounts.some((alias) => !isXOAuthAccountRegistered(status?.oauth_status, alias));
  const hasUnconnectedXAccount =
    xOAuthPanelVisible &&
    activeXAccounts.some((alias) => !isXOAuthAccountConnected(status?.oauth_status, alias));

  useEffect(() => {
    if (!hasUnregisteredXAccount && !hasUnconnectedXAccount) {
      return;
    }
    const handleFocus = () => {
      void refreshStatus();
    };
    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        void refreshStatus();
      }
    };
    window.addEventListener('focus', handleFocus);
    document.addEventListener('visibilitychange', handleVisibilityChange);

    let intervalId: ReturnType<typeof setInterval> | null = null;
    if (hasUnregisteredXAccount) {
      intervalId = setInterval(() => {
        if (!document.hidden) {
          void refreshStatus();
        }
      }, 2500);
    }

    return () => {
      window.removeEventListener('focus', handleFocus);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
      if (intervalId !== null) {
        clearInterval(intervalId);
      }
    };
  }, [hasUnregisteredXAccount, hasUnconnectedXAccount, refreshStatus]);

  useEffect(() => {
    const transitionedToConnected = !prevGoogleOAuthConnectedRef.current && googleOAuthConnected;
    prevGoogleOAuthConnectedRef.current = googleOAuthConnected;
    if (transitionedToConnected && googleAuthState.kind === 'ready') {
      setGoogleAuthState({ kind: 'idle' });
    }
  }, [googleOAuthConnected, googleAuthState.kind]);

  const clampedQueueIndex = Math.min(queueIndex, Math.max(selectedAddons.length - 1, 0));

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }, [clampedQueueIndex]);

  if (selectedAddons.length === 0) {
    return (
      <section aria-labelledby="step-addon-config-heading">
        <Card variant="glass" className={CARD_SHELL_CENTERED_CLASS}>
          <div className="my-2 mb-[22px] text-center">
            <div
              className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
              aria-hidden="true"
            >
              {DEFAULT_ADDON_LOGO}
            </div>
            <h1 id="step-addon-config-heading" className={HERO_TITLE_CLASS}>
              Connect Apps
            </h1>
            <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
              No add-ons are currently queued for configuration.
            </p>
          </div>
          <div className="mt-3 flex flex-wrap items-center justify-center gap-2.5 pt-1.5">
            <Button variant="secondary" className={BTN_SECONDARY_CLASS} onClick={() => setStep(6)}>
              Choose Add-ons
            </Button>
            <Button variant="primary" className={BTN_PRIMARY_CLASS} onClick={() => setStep(8)}>
              Continue to Finish →
            </Button>
          </div>
        </Card>
      </section>
    );
  }

  const safeIndex = clampedQueueIndex;
  const currentAddon = selectedAddons[safeIndex]!;
  const displayName = ADDON_TITLES[currentAddon] ?? currentAddon;
  const addonSubtitle =
    ADDON_SUBTITLES[currentAddon] ??
    'Your credentials are saved securely and never shown again.';
  const heroIcon = ADDON_LOGOS[currentAddon] ?? DEFAULT_ADDON_LOGO;
  const configuredKeys = status?.configured_keys ?? {};
  const isLastInQueue = safeIndex >= selectedAddons.length - 1;
  const botMentionName = status?.discord_bot?.username?.trim() || assistantName;
  const customPrompt = `@${botMentionName} how do I give you access to Notion?`;
  const cloudflareTokenUrl = buildCloudflareTokenUrl(assistantName);
  const xCallbackFullUrl = validXCallbackBase ? `${xCallbackBaseTrimmed}/oauth/x/callback` : '';
  const googleRedirectUri = `${funnelBaseUrl || window.location.origin}/oauth2callback`;
  const resolvedGoogleEmail = primaryEmail.trim() || assistantEmail.trim() || googleAuthEmail.trim();
  const showGoogleEmailFallback = !primaryEmail.trim() && !assistantEmail.trim();
  const progressionBlocker = getAddonProgressionBlocker({
    currentAddon,
    isLastInQueue,
    submitStateKind: submitState.kind,
    configuredKeys,
    googleClientId,
    googleClientSecret,
    googleOAuthConnected,
    googleWaiting: googleAuthState.kind === 'loading' || googleAuthState.kind === 'waiting',
    bskyAccounts,
    xClientId,
    xClientSecret,
    validXCallbackBase,
    xAccounts,
    activeXAccounts,
    hasUnconnectedXAccount,
    xSyncing: hasUnregisteredXAccount,
    haToken,
    cfToken,
    twilioAccountSid,
    twilioAuthToken,
    twilioFromNumber,
    funnelBaseUrl,
    twilioWebhookBaseUrl,
    twilioGeminiApiKey,
  });

  async function copyToClipboard(
    text: string,
    setTargetState: (next: 'idle' | 'copied' | 'error') => void,
  ): Promise<void> {
    try {
      if (!navigator.clipboard?.writeText) {
        throw new Error('Clipboard unavailable');
      }
      await navigator.clipboard.writeText(text);
      setTargetState('copied');
    } catch {
      setTargetState('error');
    }
  }

  function moveNext(): void {
    cancelGoogleAuthRetry();
    setSubmitState({ kind: 'idle' });
    setCopyState('idle');
    setGoogleCopyState('idle');
    setXCopyState('idle');
    setGoogleAuthState({ kind: 'idle' });
    setGoogleFormDirty(false);
    if (isLastInQueue) {
      setStep(8);
    } else {
      setQueueIndex(safeIndex + 1);
    }
  }

  function handleBack(): void {
    cancelGoogleAuthRetry();
    setSubmitState({ kind: 'idle' });
    setCopyState('idle');
    setGoogleCopyState('idle');
    setXCopyState('idle');
    setGoogleAuthState({ kind: 'idle' });
    setGoogleFormDirty(false);
    if (safeIndex > 0) {
      setQueueIndex(safeIndex - 1);
    } else {
      setStep(6);
    }
  }

  async function saveCurrentAddon(): Promise<ConfigureAddonResponse> {
    const req = buildRequest();
    const response = await apiClient.configureAddon(currentAddon, req);
    const nextKeys = optimisticConfiguredKeys(currentAddon, req);
    useWizardStore.setState((prev) => ({
      completedSteps: { ...prev.completedSteps, 6: true, 7: true },
      status: {
        ...(prev.status ?? { mode: 'first_boot' as const }),
        configured_keys: {
          ...prev.status?.configured_keys,
          ...nextKeys,
        },
      },
    }));
    void refreshStatus();
    markAddonSaved(currentAddon);
    if (currentAddon === 'google') {
      setGoogleFormDirty(false);
    }
    return response;
  }

  async function handleStartGoogleAuth(): Promise<void> {
    if (!resolvedGoogleEmail) {
      setGoogleAuthState({
        kind: 'error',
        message: 'Enter a Google email address to authorize.',
      });
      return;
    }
    cancelGoogleAuthRetry();
    const attemptId = googleAuthAttemptRef.current;
    const email = resolvedGoogleEmail;
    setGoogleAuthState({ kind: 'loading' });

    if (!googleCredentialsSaved || googleFormDirty) {
      setSubmitState({ kind: 'submitting' });
      try {
        const response = await saveCurrentAddon();
        if (googleAuthAttemptRef.current !== attemptId) return;
        setSubmitState({
          kind: 'success',
          response,
          message: 'Google Workspace configuration saved.',
        });
      } catch (err: unknown) {
        if (googleAuthAttemptRef.current !== attemptId) return;
        setSubmitState({ kind: 'idle' });
        const message =
          err instanceof Error ? err.message : 'Failed to save Google Workspace configuration.';
        setGoogleAuthState({ kind: 'error', message });
        return;
      }
    }

    const startedAt = Date.now();

    const attempt = async (): Promise<void> => {
      try {
        const res = await apiClient.startGoogleAuth(email);
        if (googleAuthAttemptRef.current !== attemptId) return;
        setGoogleAuthState({
          kind: 'ready',
          authUrl: res.auth_url,
        });
      } catch (err: unknown) {
        if (googleAuthAttemptRef.current !== attemptId) return;
        if (err instanceof ApiError && err.status === 503) {
          const elapsed = Date.now() - startedAt;
          if (elapsed >= GOOGLE_AUTH_RETRY_TIMEOUT_MS) {
            setGoogleAuthState({ kind: 'error', message: GOOGLE_AUTH_TIMEOUT_MESSAGE });
            return;
          }
          setGoogleAuthState({
            kind: 'waiting',
            message: err.message.trim() || GOOGLE_AUTH_WAITING_MESSAGE,
          });
          const delay = Math.min(GOOGLE_AUTH_RETRY_INTERVAL_MS, GOOGLE_AUTH_RETRY_TIMEOUT_MS - elapsed);
          googleAuthTimerRef.current = setTimeout(() => {
            googleAuthTimerRef.current = null;
            if (googleAuthAttemptRef.current !== attemptId) return;
            void attempt();
          }, delay);
          return;
        }
        const message =
          err instanceof Error
            ? err.message
            : 'Google Workspace is not ready yet. Wait a moment for it to start and try again.';
        setGoogleAuthState({ kind: 'error', message });
      }
    };

    await attempt();
  }

  function buildRequest(): ConfigureAddonRequest {
    const req: ConfigureAddonRequest = {};
    if (currentAddon === 'google') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'GOOGLE_OAUTH_CLIENT_SECRET', googleClientSecret);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      if (googleClientId.trim()) req.client_id = googleClientId.trim();
      req.callback_base_url = funnelBaseUrl || window.location.origin;
      if (primaryEmail.trim()) req.primary_email = primaryEmail.trim();
      if (assistantEmail.trim()) req.assistant_email = assistantEmail.trim();
      if (discordChannelId.trim()) req.channel_id = discordChannelId.trim();
      if (timezone.trim()) req.timezone = timezone.trim();
      req.enable_gmail = enableGmail;
      req.enable_calendar = enableCalendar;
      return req;
    }

    if (currentAddon === 'bluesky') {
      const secrets: Record<string, string> = {};
      const accounts: SocialAccountInput[] = bskyAccounts
        .filter((a) => a.alias.trim() !== '')
        .map((a) => {
          const alias = a.alias.trim().toLowerCase();
          const entry: SocialAccountInput = {
            alias,
            require_approval_on_writes: a.requireApproval,
            watch_events: a.watchEvents,
          };
          if (a.handle.trim()) entry.handle = a.handle.trim();
          if (discordChannelId.trim()) entry.channel_id = discordChannelId.trim();
          const envKey = toEnvSegment(alias);
          if (envKey) setIfNonEmpty(secrets, `BSKY_${envKey}_APP_PASSWORD`, a.appPassword);
          return entry;
        });
      req.accounts = accounts;
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      return req;
    }

    if (currentAddon === 'x') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'X_OAUTH_CLIENT_SECRET', xClientSecret);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      if (xClientId.trim()) req.client_id = xClientId.trim();
      if (effectiveXCallbackBaseUrl) req.callback_base_url = effectiveXCallbackBaseUrl;
      req.accounts = xAccounts
        .filter((a) => a.alias.trim() !== '')
        .map((a) => {
          const scopes = a.scopes
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean);
          const entry: SocialAccountInput = {
            alias: a.alias.trim().toLowerCase(),
            watch_events: a.watchEvents,
          };
          if (scopes.length > 0) entry.scopes = scopes;
          return entry;
        });
      return req;
    }

    if (currentAddon === 'homeassistant') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'HA_TOKEN', haToken);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      return req;
    }

    if (currentAddon === 'twilio') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'TWILIO_AUTH_TOKEN', twilioAuthToken);
      setIfNonEmpty(secrets, 'GEMINI_HARNESS_API_KEY', twilioGeminiApiKey);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      if (twilioAccountSid.trim()) req.twilio_account_sid = twilioAccountSid.trim();
      if (twilioFromNumber.trim()) req.twilio_from_number = twilioFromNumber.trim();
      const effectiveTwilioWebhookBaseUrl = (funnelBaseUrl || twilioWebhookBaseUrl).trim();
      if (effectiveTwilioWebhookBaseUrl) req.public_webhook_base_url = effectiveTwilioWebhookBaseUrl;
      const allowlist = twilioSmsAllowlist
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      if (allowlist.length > 0) req.sms_reply_allowlist = allowlist;
      return req;
    }

    const secrets: Record<string, string> = {};
    setIfNonEmpty(secrets, 'CLOUDFLARE_MCP_TOKEN', cfToken);
    if (Object.keys(secrets).length > 0) req.secrets = secrets;
    return req;
  }

  async function handleSubmit(e: FormEvent): Promise<void> {
    e.preventDefault();
    if (currentAddon === 'bluesky') {
      const aliasError = validateBlueskyAliases(bskyAccounts);
      if (aliasError) {
        setSubmitState({ kind: 'error', message: aliasError });
        return;
      }
    }
    setSubmitState({ kind: 'submitting' });
    try {
      const response = await saveCurrentAddon();
      const hasFollowUpDetails =
        (currentAddon === 'x' && Boolean(validXCallbackBase) && activeXAccounts.length > 0) ||
        Boolean(response.pr?.url) ||
        response.twilio_webhooks_status === 'error';
      if (!hasFollowUpDetails) {
        moveNext();
        return;
      }
      setSubmitState({
        kind: 'success',
        response,
        message: `${displayName} configuration saved.`,
      });
    } catch (err: unknown) {
      setSubmitState({ kind: 'error', message: (err as Error).message });
    }
  }

  function addBskyAccount(): void {
    const id = nextDraftId;
    setNextDraftId(id + 1);
    setBskyAccounts((prev) => [
      ...prev,
      { id, alias: '', handle: '', appPassword: '', requireApproval: true, watchEvents: false },
    ]);
  }

  function addXAccount(): void {
    const id = nextDraftId;
    setNextDraftId(id + 1);
    setXAccounts((prev) => [
      ...prev,
      { id, alias: '', scopes: 'tweet.read,users.read,offline.access', watchEvents: false },
    ]);
  }

  return (
    <section aria-labelledby="step-addon-config-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <nav
            className="mb-1 flex max-w-full flex-wrap items-center justify-center gap-1.5"
            aria-label="Selected apps progress"
          >
            {selectedAddons.map((addon, idx) => {
              const isActive = idx === safeIndex;
              const isDone = isAddonConfigured(addon, status, savedAddons);
              const shortTitle = ADDON_SHORT_TITLES[addon] ?? ADDON_TITLES[addon] ?? addon;
              const icon = ADDON_LOGOS[addon] ?? DEFAULT_ADDON_LOGO;
              const stateClass = isActive
                ? 'border-accent/65 bg-accent/16 text-ink'
                : isDone
                  ? 'border-ok/45 bg-ok/10 text-ink'
                  : 'border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] text-[var(--ae-subtle-ink)]';
              return (
                <button
                  key={addon}
                  type="button"
                  className={`${SUBSTEP_BASE_CLASS} ${stateClass}`}
                  aria-current={isActive ? 'step' : undefined}
                  aria-label={`${shortTitle}${isDone ? ' (configured)' : ''}`}
                  data-active={isActive ? 'true' : 'false'}
                  data-completed={isDone ? 'true' : 'false'}
                  onClick={() => {
                    setQueueIndex(idx);
                    setSubmitState({ kind: 'idle' });
                    setCopyState('idle');
                    setGoogleCopyState('idle');
                    setXCopyState('idle');
                    setGoogleAuthState({ kind: 'idle' });
                    setGoogleFormDirty(false);
                  }}
                >
                  <span
                    className="inline-flex size-[15px] shrink-0 items-center justify-center [&>svg]:block [&>svg]:size-[15px]"
                    aria-hidden="true"
                  >
                    {icon}
                  </span>
                  <span className="whitespace-nowrap">{shortTitle}</span>
                  {isDone ? (
                    <span
                      className="inline-flex size-[15px] shrink-0 items-center justify-center rounded-full bg-ok text-canvas"
                      aria-hidden="true"
                    >
                      {SUBSTEP_CHECK_ICON}
                    </span>
                  ) : null}
                </button>
              );
            })}
          </nav>
          <div
            className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-accent/14 text-accent"
            aria-hidden="true"
          >
            {heroIcon}
          </div>
          <h1 id="step-addon-config-heading" className={HERO_TITLE_CLASS}>
            {currentAddon === 'custom' ? displayName : `Connect ${displayName}`}
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            {addonSubtitle}
          </p>
        </div>

        {status?.oauth_status_error &&
        currentAddon === 'x' &&
        (submitState.kind === 'success' || Boolean(configuredKeys['X_OAUTH_CLIENT_SECRET'])) ? (
          <div className={OAUTH_PANEL_CLASS}>
            OAuth status check note: {status.oauth_status_error}
          </div>
        ) : null}

        <form className="flex flex-col gap-3.5" onSubmit={(e) => void handleSubmit(e)}>
          {currentAddon === 'google' ? (
            <>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field.Root className="gap-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="google-client-id"
                    >
                      Google OAuth Client ID
                    </Field.Label>
                  </div>
                  <Field.Control
                    id="google-client-id"
                    type="text"
                    className={STEP_INPUT_CLASS}
                    value={googleClientId}
                    onChange={(e) => {
                      setGoogleClientId(e.target.value);
                      setGoogleFormDirty(true);
                    }}
                    placeholder="123456.apps.googleusercontent.com"
                    autoComplete="off"
                    required
                  />
                </Field.Root>
                <Field.Root className="gap-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="google-client-secret"
                    >
                      Google OAuth Client Secret
                    </Field.Label>
                    {configuredKeys['GOOGLE_OAUTH_CLIENT_SECRET'] ? (
                      <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                        Configured
                      </Badge>
                    ) : null}
                  </div>
                  <PasswordField.Root>
                    <PasswordField.Group className={SECRET_GROUP_CLASS}>
                      <PasswordField.Input
                        id="google-client-secret"
                        className={SECRET_INPUT_CLASS}
                        value={googleClientSecret}
                        onChange={(e) => {
                          setGoogleClientSecret(e.target.value);
                          setGoogleFormDirty(true);
                        }}
                        placeholder="Paste secret"
                        autoComplete="off"
                        required={!configuredKeys['GOOGLE_OAUTH_CLIENT_SECRET']}
                      />
                      <PasswordField.Toggle />
                    </PasswordField.Group>
                  </PasswordField.Root>
                </Field.Root>
              </div>
              <Disclosure summary="Need help getting a Google OAuth Client ID and Secret?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    <a
                      href="https://console.cloud.google.com/projectcreate"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Create a Google Cloud project
                    </a>{' '}
                    (or pick an existing one from the project selector in the top bar).
                  </li>
                  <li>
                    Enable the{' '}
                    <a
                      href="https://console.cloud.google.com/apis/library/gmail.googleapis.com"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Gmail API
                    </a>{' '}
                    and{' '}
                    <a
                      href="https://console.cloud.google.com/apis/library/calendar-json.googleapis.com"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Google Calendar API
                    </a>{' '}
                    for that project.
                  </li>
                  <li>
                    Open{' '}
                    <a
                      href="https://console.cloud.google.com/auth/overview"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Google Auth Platform
                    </a>
                    , click <strong>Get Started</strong> (if prompted), choose <strong>External</strong>{' '}
                    under <strong>Audience</strong>, and add your email under{' '}
                    <strong>Audience → Test users</strong> while the app is in testing mode.
                  </li>
                  <li>
                    Open{' '}
                    <a
                      href="https://console.cloud.google.com/auth/clients"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Google Auth Platform Clients
                    </a>
                    , click <strong>Create client</strong>, choose <strong>Web application</strong>, add
                    the redirect URI below under <strong>Authorized redirect URIs</strong>, and copy the{' '}
                    <strong>Client ID</strong> and <strong>Client Secret</strong> above.
                    <div className={CALLBACK_PREVIEW_CLASS}>
                      <code className="min-w-0 break-all font-mono text-[0.78rem] text-ink">
                        {googleRedirectUri}
                      </code>
                      <Button
                        variant="secondary"
                        size="sm"
                        className={BTN_SECONDARY_SM_CLASS}
                        onClick={() => void copyToClipboard(googleRedirectUri, setGoogleCopyState)}
                      >
                        {googleCopyState === 'copied'
                          ? 'Copied!'
                          : googleCopyState === 'error'
                            ? 'Copy failed'
                            : 'Copy Redirect URI'}
                      </Button>
                    </div>
                  </li>
                </ol>
              </Disclosure>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="google-primary-email"
                  >
                    Primary Email (optional)
                  </Field.Label>
                  <Field.Control
                    id="google-primary-email"
                    type="email"
                    className={STEP_INPUT_CLASS}
                    value={primaryEmail}
                    onChange={(e) => {
                      setPrimaryEmail(e.target.value);
                      setGoogleFormDirty(true);
                      if (googleAuthState.kind === 'ready') setGoogleAuthState({ kind: 'idle' });
                    }}
                    placeholder="you@example.com"
                  />
                </Field.Root>
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="google-assistant-email"
                  >
                    Assistant Email (optional)
                  </Field.Label>
                  <Field.Control
                    id="google-assistant-email"
                    type="email"
                    className={STEP_INPUT_CLASS}
                    value={assistantEmail}
                    onChange={(e) => {
                      setAssistantEmail(e.target.value);
                      setGoogleFormDirty(true);
                      if (googleAuthState.kind === 'ready') setGoogleAuthState({ kind: 'idle' });
                    }}
                    placeholder="assistant@example.com"
                  />
                </Field.Root>
              </div>
              <div className={SWITCH_GROUP_CLASS}>
                <label className={SWITCH_ROW_CLASS}>
                  <span className="text-[0.88rem] text-ink">Enable Gmail</span>
                  <Switch
                    checked={enableGmail}
                    onCheckedChange={(checked) => {
                      setEnableGmail(checked);
                      setGoogleFormDirty(true);
                    }}
                  />
                </label>
                <label
                  className={`${SWITCH_ROW_CLASS} border-t-[0.5px] border-[var(--ae-hairline)]`}
                >
                  <span className="text-[0.88rem] text-ink">Enable Calendar</span>
                  <Switch
                    checked={enableCalendar}
                    onCheckedChange={(checked) => {
                      setEnableCalendar(checked);
                      setGoogleFormDirty(true);
                    }}
                  />
                </label>
              </div>
              {showGoogleAuthPanel ? (
                <div className={OAUTH_PANEL_CLASS}>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <strong>Authorize Google Account</strong>
                    {submitState.kind === 'success' || googleOAuthConnected ? (
                      <div className="inline-flex flex-wrap items-center gap-1.5">
                        {submitState.kind === 'success' ? (
                          <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                            Config saved
                          </Badge>
                        ) : null}
                        {googleOAuthConnected ? (
                          <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                            Connected
                          </Badge>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                  {googleOAuthConnected && googleAuthState.kind === 'idle' ? (
                    <StatusBanner variant="success" message="Google account connected." />
                  ) : null}
                  {showGoogleEmailFallback ? (
                    <Field.Root className="gap-1.5">
                      <Field.Label
                        className="text-[0.85rem] font-semibold text-ink"
                        htmlFor="google-auth-email"
                      >
                        Google Account Email
                      </Field.Label>
                      <Field.Control
                        id="google-auth-email"
                        type="email"
                        className={STEP_INPUT_CLASS}
                        value={googleAuthEmail}
                        onChange={(e) => {
                          setGoogleAuthEmail(e.target.value);
                          if (googleAuthState.kind === 'ready') setGoogleAuthState({ kind: 'idle' });
                        }}
                        placeholder="you@example.com"
                      />
                    </Field.Root>
                  ) : null}
                  {googleAuthState.kind === 'loading' || googleAuthState.kind === 'waiting' ? (
                    <div className="flex flex-col gap-2.5 pt-2" role="status" aria-live="polite">
                      <div className="flex items-start gap-2.5">
                        <Spinner size="sm" className="mt-0.5 text-accent" />
                        <div className="flex min-w-0 flex-col gap-0.5">
                          <span className="text-[0.84rem] leading-[1.35] font-semibold text-ink">
                            {googleAuthState.kind === 'waiting'
                              ? googleAuthState.message
                              : GOOGLE_AUTH_WAITING_MESSAGE}
                          </span>
                          <span className="text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                            Your sign-in button will unlock automatically in a few seconds.
                          </span>
                        </div>
                      </div>
                      <Progress.Root
                        value={null}
                        size="sm"
                        aria-label={
                          googleAuthState.kind === 'waiting'
                            ? googleAuthState.message
                            : GOOGLE_AUTH_WAITING_MESSAGE
                        }
                      >
                        <Progress.Track>
                          <Progress.Indicator />
                        </Progress.Track>
                      </Progress.Root>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center gap-2.5">
                      {googleAuthState.kind === 'ready' ? (
                        <a
                          href={googleAuthState.authUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          className={LINK_PRIMARY_SM_CLASS}
                        >
                          Continue to Google Sign-In ↗
                        </a>
                      ) : (
                        <Button
                          variant="secondary"
                          size="sm"
                          className={BTN_SECONDARY_SM_CLASS}
                          disabled={!resolvedGoogleEmail || submitState.kind === 'submitting'}
                          onClick={() => void handleStartGoogleAuth()}
                        >
                          {googleOAuthConnected ? 'Reconnect Google' : 'Sign in with Google'}
                        </Button>
                      )}
                    </div>
                  )}
                  {googleAuthState.kind === 'ready' ? (
                    <p className="mt-1 mb-0 text-[0.8rem] text-[var(--ae-subtle-ink)]">
                      Opens Google sign-in in a new tab. Come back here once authorized.
                    </p>
                  ) : null}
                  {googleAuthState.kind === 'error' ? (
                    <StatusBanner variant="error" message={googleAuthState.message} />
                  ) : null}
                </div>
              ) : null}
            </>
          ) : null}

          {currentAddon === 'bluesky' ? (
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <strong>Bluesky Accounts</strong>
                <Button
                  variant="secondary"
                  size="sm"
                  className={BTN_SECONDARY_SM_CLASS}
                  onClick={addBskyAccount}
                >
                  + Add Bluesky Account
                </Button>
              </div>
              {bskyAccounts.map((acct, idx) => (
                <div key={acct.id} className={ACCOUNT_CARD_CLASS}>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[0.875rem] font-semibold tracking-[-0.015em] text-ink tabular-nums">
                      Bluesky Account {idx + 1}
                    </span>
                    {bskyAccounts.length > 1 ? (
                      <Button
                        variant="secondary"
                        size="sm"
                        className={BTN_SECONDARY_SM_CLASS}
                        onClick={() => setBskyAccounts((prev) => prev.filter((item) => item.id !== acct.id))}
                      >
                        Remove
                      </Button>
                    ) : null}
                  </div>
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <Field.Root className="gap-1.5">
                      <Field.Label
                        className="text-[0.85rem] font-semibold text-ink"
                        htmlFor={`bsky-alias-${acct.id}`}
                      >
                        Account nickname
                      </Field.Label>
                      <Field.Control
                        id={`bsky-alias-${acct.id}`}
                        type="text"
                        className={STEP_INPUT_CLASS}
                        value={acct.alias}
                        onChange={(e) =>
                          setBskyAccounts((prev) =>
                            prev.map((item) =>
                              item.id === acct.id ? { ...item, alias: e.target.value.toLowerCase() } : item,
                            ),
                          )
                        }
                        placeholder="e.g. personal, bot"
                        required
                      />
                      <span className="mt-1 text-[0.8rem] text-[var(--ae-subtle-ink)]">
                        Short internal name {assistantName} uses to tell accounts apart (lowercase letters, numbers, -, _).
                      </span>
                    </Field.Root>
                    <Field.Root className="gap-1.5">
                      <Field.Label
                        className="text-[0.85rem] font-semibold text-ink"
                        htmlFor={`bsky-handle-${acct.id}`}
                      >
                        Handle
                      </Field.Label>
                      <Field.Control
                        id={`bsky-handle-${acct.id}`}
                        type="text"
                        className={STEP_INPUT_CLASS}
                        value={acct.handle}
                        onChange={(e) =>
                          setBskyAccounts((prev) =>
                            prev.map((item) => (item.id === acct.id ? { ...item, handle: e.target.value } : item)),
                          )
                        }
                        placeholder="name.bsky.social"
                        required
                      />
                    </Field.Root>
                    <Field.Root className="field gap-1.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Field.Label
                          className="text-[0.85rem] font-semibold text-ink"
                          htmlFor={`bsky-pw-${acct.id}`}
                        >
                          App Password
                        </Field.Label>
                        {toEnvSegment(acct.alias) &&
                        configuredKeys[`BSKY_${toEnvSegment(acct.alias)}_APP_PASSWORD`] ? (
                          <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                            Configured
                          </Badge>
                        ) : null}
                      </div>
                      <PasswordField.Root>
                        <PasswordField.Group className={SECRET_GROUP_CLASS}>
                          <PasswordField.Input
                            id={`bsky-pw-${acct.id}`}
                            className={SECRET_INPUT_CLASS}
                            value={acct.appPassword}
                            onChange={(e) =>
                              setBskyAccounts((prev) =>
                                prev.map((item) =>
                                  item.id === acct.id ? { ...item, appPassword: e.target.value } : item,
                                ),
                              )
                            }
                            placeholder="xxxx-xxxx-xxxx-xxxx"
                            autoComplete="off"
                          />
                          <PasswordField.Toggle />
                        </PasswordField.Group>
                      </PasswordField.Root>
                    </Field.Root>
                  </div>
                  <Disclosure summary="Need help getting a Bluesky App Password?">
                    <ol className={HELP_STEPS_CLASS}>
                      <li>
                        Open{' '}
                        <a
                          href="https://bsky.app/settings/app-passwords"
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          Bluesky App Passwords
                        </a>{' '}
                        and click <strong>Add App Password</strong>.
                      </li>
                      <li>
                        Give it a name (for example, <strong>{assistantName}</strong>), enable direct
                        messages if desired, and paste the generated password above.
                      </li>
                    </ol>
                  </Disclosure>
                  <div className={SWITCH_GROUP_CLASS}>
                    <label className={SWITCH_ROW_CLASS}>
                      <span className="text-[0.88rem] text-ink">
                        Require approval before posting
                      </span>
                      <Switch
                        checked={acct.requireApproval}
                        onCheckedChange={(checked) =>
                          setBskyAccounts((prev) =>
                            prev.map((item) => (item.id === acct.id ? { ...item, requireApproval: checked } : item)),
                          )
                        }
                      />
                    </label>
                    <label
                      className={`${SWITCH_ROW_CLASS} border-t-[0.5px] border-[var(--ae-hairline)]`}
                    >
                      <span className="text-[0.88rem] text-ink">Watch mentions</span>
                      <Switch
                        checked={acct.watchEvents}
                        onCheckedChange={(checked) =>
                          setBskyAccounts((prev) =>
                            prev.map((item) => (item.id === acct.id ? { ...item, watchEvents: checked } : item)),
                          )
                        }
                      />
                    </label>
                  </div>
                </div>
              ))}
            </div>
          ) : null}

          {currentAddon === 'x' ? (
            <>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="x-client-id"
                  >
                    X OAuth Client ID
                  </Field.Label>
                  <Field.Control
                    id="x-client-id"
                    type="text"
                    className={STEP_INPUT_CLASS}
                    value={xClientId}
                    onChange={(e) => setXClientId(e.target.value)}
                    placeholder="Client ID"
                    required
                  />
                </Field.Root>
                <Field.Root className="gap-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="x-client-secret"
                    >
                      X OAuth Client Secret
                    </Field.Label>
                    {configuredKeys['X_OAUTH_CLIENT_SECRET'] ? (
                      <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                        Configured
                      </Badge>
                    ) : null}
                  </div>
                  <PasswordField.Root>
                    <PasswordField.Group className={SECRET_GROUP_CLASS}>
                      <PasswordField.Input
                        id="x-client-secret"
                        className={SECRET_INPUT_CLASS}
                        value={xClientSecret}
                        onChange={(e) => setXClientSecret(e.target.value)}
                        placeholder="Paste secret"
                        autoComplete="off"
                        required={!configuredKeys['X_OAUTH_CLIENT_SECRET']}
                      />
                      <PasswordField.Toggle />
                    </PasswordField.Group>
                  </PasswordField.Root>
                </Field.Root>
              </div>
              <Disclosure summary="Need help getting an X OAuth Client ID and Secret?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Open the{' '}
                    <a
                      href="https://developer.x.com/en/portal/dashboard"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      X Developer Portal
                    </a>{' '}
                    and select your project app.
                  </li>
                  <li>
                    Enable <strong>User authentication settings</strong> with <strong>OAuth 2.0</strong>{' '}
                    (Web App), add your HTTPS callback URL, and paste the <strong>Client ID</strong> and{' '}
                    <strong>Client Secret</strong> above.
                  </li>
                </ol>
              </Disclosure>
              <div className="flex flex-col gap-1.5">
                {funnelBaseUrl ? (
                  <span className="text-[0.85rem] font-semibold text-ink">X OAuth Callback URL</span>
                ) : (
                  <Field.Root className="gap-1.5">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="x-callback-base"
                    >
                      HTTPS Callback Base URL
                    </Field.Label>
                    <Field.Control
                      id="x-callback-base"
                      type="url"
                      className={STEP_INPUT_CLASS}
                      value={xCallbackBaseUrl}
                      onChange={(e) => {
                        setXCallbackTouched(true);
                        setXCopyState('idle');
                        setXCallbackBaseUrl(e.target.value);
                      }}
                      placeholder="https://oauth.example.com"
                      required
                    />
                  </Field.Root>
                )}
                {xCallbackFullUrl ? (
                  <>
                    <div className={CALLBACK_PREVIEW_CLASS}>
                      <code className="min-w-0 break-all font-mono text-[0.78rem] text-ink">
                        {xCallbackFullUrl}
                      </code>
                      <Button
                        variant="secondary"
                        size="sm"
                        className={BTN_SECONDARY_SM_CLASS}
                        onClick={() => void copyToClipboard(xCallbackFullUrl, setXCopyState)}
                      >
                        {xCopyState === 'copied'
                          ? 'Copied!'
                          : xCopyState === 'error'
                            ? 'Copy failed'
                            : 'Copy Callback URL'}
                      </Button>
                    </div>
                    <span className="mt-1 text-[0.8rem] text-[var(--ae-subtle-ink)]">
                      Must be registered under Callback URI / Redirect URL in the X Developer Portal before authorizing.
                    </span>
                  </>
                ) : null}
              </div>
              <Disclosure summary="Need help adding the X redirect URI?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Open the{' '}
                    <a
                      href="https://developer.x.com/en/portal/dashboard"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      X Developer Portal
                    </a>
                    , select your app, and open <strong>User authentication settings</strong> (click{' '}
                    <strong>Edit</strong> if already enabled).
                  </li>
                  <li>
                    Under <strong>Callback URI / Redirect URL</strong>, paste your exact callback URL from the
                    box above (or enter your HTTPS Callback Base URL first if not using Tailscale Funnel),
                    then click <strong>Save</strong> before authorizing accounts below.
                  </li>
                </ol>
              </Disclosure>
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <strong>X Accounts</strong>
                  <Button
                    variant="secondary"
                    size="sm"
                    className={BTN_SECONDARY_SM_CLASS}
                    onClick={addXAccount}
                  >
                    + Add X Account
                  </Button>
                </div>
                {xAccounts.map((acct, idx) => (
                  <div key={acct.id} className={ACCOUNT_CARD_CLASS}>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[0.875rem] font-semibold tracking-[-0.015em] text-ink tabular-nums">
                        X Account {idx + 1}
                      </span>
                      {xAccounts.length > 1 ? (
                        <Button
                          variant="secondary"
                          size="sm"
                          className={BTN_SECONDARY_SM_CLASS}
                          onClick={() => setXAccounts((prev) => prev.filter((item) => item.id !== acct.id))}
                        >
                          Remove
                        </Button>
                      ) : null}
                    </div>
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field.Root className="gap-1.5">
                        <Field.Label
                          className="text-[0.85rem] font-semibold text-ink"
                          htmlFor={`x-alias-${acct.id}`}
                        >
                          Account nickname
                        </Field.Label>
                        <Field.Control
                          id={`x-alias-${acct.id}`}
                          type="text"
                          className={STEP_INPUT_CLASS}
                          value={acct.alias}
                          onChange={(e) =>
                            setXAccounts((prev) =>
                              prev.map((item) =>
                                item.id === acct.id ? { ...item, alias: e.target.value.toLowerCase() } : item,
                              ),
                            )
                          }
                          placeholder="e.g. personal, bot"
                          required
                        />
                        <span className="mt-1 text-[0.8rem] text-[var(--ae-subtle-ink)]">
                          Short internal name {assistantName} uses to tell accounts apart (lowercase letters, numbers, -, _).
                        </span>
                      </Field.Root>
                      <div className="flex flex-col gap-1.5">
                        <span className="text-[0.85rem] font-semibold text-ink">Permissions</span>
                        <div
                          className="grid grid-cols-2 gap-x-3 gap-y-2 pt-1"
                          role="group"
                          aria-label={`X permissions for account ${idx + 1}`}
                        >
                          {X_SCOPE_OPTIONS.map((opt) => {
                            const scopeSet = parseScopeSet(acct.scopes);
                            const checked = opt.scopes.every((sc) => scopeSet.has(sc));
                            return (
                              <label
                                key={opt.id}
                                className="inline-flex cursor-pointer items-center gap-2 text-[0.82rem] text-ink"
                              >
                                <input
                                  type="checkbox"
                                  className="size-4 accent-accent"
                                  checked={checked}
                                  onChange={(e) =>
                                    setXAccounts((prev) =>
                                      prev.map((item) =>
                                        item.id === acct.id
                                          ? {
                                              ...item,
                                              scopes: toggleScopeOption(item.scopes, opt.scopes, e.target.checked),
                                            }
                                          : item,
                                      ),
                                    )
                                  }
                                />
                                <span>{opt.label}</span>
                              </label>
                            );
                          })}
                        </div>
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            </>
          ) : null}

          {currentAddon === 'homeassistant' ? (
            <>
              <Field.Root className="gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="ha-token"
                  >
                    Home Assistant Connection URL
                  </Field.Label>
                  {configuredKeys['HA_TOKEN'] ? (
                    <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                      Configured
                    </Badge>
                  ) : null}
                </div>
                <PasswordField.Root>
                  <PasswordField.Group className={SECRET_GROUP_CLASS}>
                    <PasswordField.Input
                      id="ha-token"
                      className={SECRET_INPUT_CLASS}
                      value={haToken}
                      onChange={(e) => setHaToken(e.target.value)}
                      placeholder="http://homeassistant.local:8086/..."
                      autoComplete="off"
                      required
                    />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
              </Field.Root>
              <Disclosure summary="Need help getting your Home Assistant Connection URL?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Install the open-source{' '}
                    <a
                      href="https://github.com/homeassistant-ai/ha-mcp"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Home Assistant Bridge Add-on
                    </a>{' '}
                    or HACS component inside your Home Assistant instance.
                  </li>
                  <li>
                    Open the add-on&apos;s configuration or info page in Home Assistant, copy its
                    connection URL, and paste it above.
                  </li>
                </ol>
              </Disclosure>
            </>
          ) : null}

          {currentAddon === 'cloudflare' ? (
            <>
              <Field.Root className="gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="cf-token"
                  >
                    Cloudflare API Token
                  </Field.Label>
                  {configuredKeys['CLOUDFLARE_MCP_TOKEN'] ? (
                    <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                      Configured
                    </Badge>
                  ) : null}
                </div>
                <PasswordField.Root>
                  <PasswordField.Group className={SECRET_GROUP_CLASS}>
                    <PasswordField.Input
                      id="cf-token"
                      className={SECRET_INPUT_CLASS}
                      value={cfToken}
                      onChange={(e) => setCfToken(e.target.value)}
                      placeholder="Paste token"
                      autoComplete="off"
                      required
                    />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <a
                    href={cloudflareTokenUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={LINK_SECONDARY_SM_CLASS}
                  >
                    Create pre-filled Cloudflare Token ↗
                  </a>
                </div>
              </Field.Root>
              <Disclosure summary="Need help getting a Cloudflare API Token?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Open{' '}
                    <a
                      href={cloudflareTokenUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Cloudflare API Tokens
                    </a>{' '}
                    and click <strong>Create Token</strong>.
                  </li>
                  <li>
                    Grant the permissions you want (such as <strong>Zone → DNS → Edit</strong> or{' '}
                    <strong>Workers</strong>), create the token, and paste it above.
                  </li>
                </ol>
              </Disclosure>
            </>
          ) : null}

          {currentAddon === 'twilio' ? (
            <>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="twilio-account-sid"
                  >
                    Twilio Account SID
                  </Field.Label>
                  <Field.Control
                    id="twilio-account-sid"
                    type="text"
                    className={STEP_INPUT_CLASS}
                    value={twilioAccountSid}
                    onChange={(e) => setTwilioAccountSid(e.target.value)}
                    placeholder="ACxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
                    required
                  />
                </Field.Root>
                <Field.Root className="gap-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="twilio-auth-token"
                    >
                      Twilio Auth Token
                    </Field.Label>
                    {configuredKeys['TWILIO_AUTH_TOKEN'] ? (
                      <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                        Configured
                      </Badge>
                    ) : null}
                  </div>
                  <PasswordField.Root>
                    <PasswordField.Group className={SECRET_GROUP_CLASS}>
                      <PasswordField.Input
                        id="twilio-auth-token"
                        className={SECRET_INPUT_CLASS}
                        value={twilioAuthToken}
                        onChange={(e) => setTwilioAuthToken(e.target.value)}
                        placeholder="Paste auth token"
                        autoComplete="off"
                        required={!configuredKeys['TWILIO_AUTH_TOKEN']}
                      />
                      <PasswordField.Toggle />
                    </PasswordField.Group>
                  </PasswordField.Root>
                </Field.Root>
              </div>
              <div className={funnelBaseUrl ? undefined : 'grid grid-cols-1 gap-3 sm:grid-cols-2'}>
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="twilio-from-number"
                  >
                    Twilio Phone Number
                  </Field.Label>
                  <Field.Control
                    id="twilio-from-number"
                    type="tel"
                    className={STEP_INPUT_CLASS}
                    value={twilioFromNumber}
                    onChange={(e) => setTwilioFromNumber(e.target.value)}
                    placeholder="+15551234567"
                    required
                  />
                </Field.Root>
                {!funnelBaseUrl ? (
                  <Field.Root className="gap-1.5">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="twilio-webhook-url"
                    >
                      Public Webhook Base URL
                    </Field.Label>
                    <Field.Control
                      id="twilio-webhook-url"
                      type="url"
                      className={STEP_INPUT_CLASS}
                      value={twilioWebhookBaseUrl}
                      onChange={(e) => {
                        setTwilioWebhookTouched(true);
                        setTwilioWebhookBaseUrl(e.target.value);
                      }}
                      placeholder="https://voice.example.com"
                      required
                    />
                  </Field.Root>
                ) : null}
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field.Root className="gap-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Field.Label
                      className="text-[0.85rem] font-semibold text-ink"
                      htmlFor="twilio-gemini-key"
                    >
                      Gemini API Key
                    </Field.Label>
                    {configuredKeys['GEMINI_HARNESS_API_KEY'] ? (
                      <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                        Configured
                      </Badge>
                    ) : null}
                  </div>
                  <PasswordField.Root>
                    <PasswordField.Group className={SECRET_GROUP_CLASS}>
                      <PasswordField.Input
                        id="twilio-gemini-key"
                        className={SECRET_INPUT_CLASS}
                        value={twilioGeminiApiKey}
                        onChange={(e) => setTwilioGeminiApiKey(e.target.value)}
                        placeholder="Paste Gemini API key"
                        autoComplete="off"
                        required={!configuredKeys['GEMINI_HARNESS_API_KEY']}
                      />
                      <PasswordField.Toggle />
                    </PasswordField.Group>
                  </PasswordField.Root>
                </Field.Root>
                <Field.Root className="gap-1.5">
                  <Field.Label
                    className="text-[0.85rem] font-semibold text-ink"
                    htmlFor="twilio-sms-allowlist"
                  >
                    SMS Reply Allowlist (optional)
                  </Field.Label>
                  <Field.Control
                    id="twilio-sms-allowlist"
                    type="text"
                    className={STEP_INPUT_CLASS}
                    value={twilioSmsAllowlist}
                    onChange={(e) => setTwilioSmsAllowlist(e.target.value)}
                    placeholder="+15559876543, +15551112222"
                  />
                </Field.Root>
              </div>
              <Disclosure summary="Need help getting your Twilio credentials and webhook URL?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Open the{' '}
                    <a
                      href="https://console.twilio.com"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Twilio Console
                    </a>{' '}
                    and copy your <strong>Account SID</strong>, <strong>Auth Token</strong>, and{' '}
                    <strong>Phone Number</strong> with country code (e.g. +15551234567).
                  </li>
                  <li>
                    Enter the HTTPS base URL where Twilio can deliver incoming call and SMS webhooks
                    (for example, your Tailscale Funnel or reverse proxy URL).
                  </li>
                </ol>
              </Disclosure>
              <Disclosure summary="Need help getting a Gemini API key?">
                <ol className={HELP_STEPS_CLASS}>
                  <li>
                    Open{' '}
                    <a
                      href="https://aistudio.google.com/apikey"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Google AI Studio
                    </a>{' '}
                    and click <strong>Create API key</strong>.
                  </li>
                  <li>
                    Paste the key above to power live voice call audio (leave blank if already saved
                    during engine setup).
                  </li>
                </ol>
              </Disclosure>
            </>
          ) : null}

          {currentAddon === 'custom' ? (
            <div className="flex flex-col gap-2.5 rounded-[14px] border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-4 py-3.5 text-left shadow-[var(--ae-card-highlight)]">
              <div className="flex items-center justify-between gap-2 text-[0.92rem]">
                <strong>Ask {assistantName} to add it</strong>
                <Badge
                  tone="info"
                  size="sm"
                  className="border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-info"
                >
                  Self-configuring
                </Badge>
              </div>
              <p className="m-0 text-[0.86rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                Once setup finishes, send a message like this in Discord and {assistantName} will
                walk you through the process.
              </p>
              <pre className="my-3 rounded-[14px] border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] p-[18px] text-left text-[0.94rem] leading-[1.55] whitespace-pre-wrap shadow-[var(--ae-card-highlight)] [overflow-wrap:anywhere]">
                {customPrompt}
              </pre>
              <div className="flex flex-wrap items-center gap-2.5">
                <Button
                  variant="secondary"
                  size="sm"
                  className={BTN_SECONDARY_SM_CLASS}
                  onClick={() => void copyToClipboard(customPrompt, setCopyState)}
                >
                  {copyState === 'copied'
                    ? 'Copied!'
                    : copyState === 'error'
                      ? 'Copy failed'
                      : 'Copy Prompt'}
                </Button>
              </div>
            </div>
          ) : null}

          {submitState.kind === 'error' ? (
            <StatusBanner variant="error" message={submitState.message} />
          ) : null}

          {submitState.kind === 'success' ? (
            <>
              {currentAddon !== 'google' &&
              !(currentAddon === 'x' && validXCallbackBase && activeXAccounts.length > 0) ? (
                <StatusBanner variant="success" message={submitState.message} />
              ) : null}
              {submitState.response.twilio_webhooks_status === 'wired' ? (
                <StatusBanner
                  variant="success"
                  message="Twilio voice & SMS webhooks wired automatically."
                />
              ) : null}
              {submitState.response.twilio_webhooks_status === 'error' ? (
                <StatusBanner
                  variant="error"
                  message={
                    submitState.response.twilio_webhooks_error
                      ? `Twilio webhooks could not be wired automatically: ${submitState.response.twilio_webhooks_error}`
                      : 'Twilio webhooks could not be wired automatically.'
                  }
                />
              ) : null}
              {currentAddon === 'x' && validXCallbackBase && activeXAccounts.length > 0 ? (
                <div className={OAUTH_PANEL_CLASS}>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <strong>Authorize X Accounts</strong>
                    <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                      Config saved
                    </Badge>
                  </div>
                  {hasUnregisteredXAccount ? (
                    <div className="flex flex-col gap-2.5 pt-2" role="status" aria-live="polite">
                      <div className="flex items-start gap-2.5">
                        <Spinner size="sm" className="mt-0.5 text-accent" />
                        <div className="flex min-w-0 flex-col gap-0.5">
                          <span className="text-[0.84rem] leading-[1.35] font-semibold text-ink">
                            Syncing the X connector…
                          </span>
                          <span className="text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                            Your authorize button will unlock automatically in a few seconds.
                          </span>
                        </div>
                      </div>
                      <Progress.Root value={null} size="sm" aria-label="Syncing the X connector…">
                        <Progress.Track>
                          <Progress.Indicator />
                        </Progress.Track>
                      </Progress.Root>
                    </div>
                  ) : null}
                  {activeXAccounts.some((alias) => isXOAuthAccountRegistered(status?.oauth_status, alias)) ? (
                    <div className="flex flex-wrap items-center gap-2.5">
                      {activeXAccounts.map((alias) => {
                        const registered = isXOAuthAccountRegistered(status?.oauth_status, alias);
                        if (!registered) return null;
                        const connected = isXOAuthAccountConnected(status?.oauth_status, alias);
                        return (
                          <div key={alias} className="mt-2 flex flex-wrap items-center gap-2">
                            <a
                              href={buildXAuthorizeUrl(validXCallbackBase, alias)}
                              target="_blank"
                              rel="noopener noreferrer"
                              className={LINK_PRIMARY_SM_CLASS}
                            >
                              Authorize @{alias} on X ↗
                            </a>
                            {connected ? (
                              <Badge tone="ok" size="sm" className={CONFIGURED_BADGE_CLASS}>
                                Connected
                              </Badge>
                            ) : null}
                          </div>
                        );
                      })}
                    </div>
                  ) : null}
                </div>
              ) : null}
              {submitState.response.pr?.url ? (
                <div className="flex flex-col gap-1.5 rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-4 py-3.5 text-[0.8125rem] break-words text-ink">
                  <div>
                    <strong>Config Pull Request:</strong>{' '}
                    <a href={submitState.response.pr.url} target="_blank" rel="noreferrer">
                      {submitState.response.pr.url}
                    </a>
                  </div>
                </div>
              ) : null}
            </>
          ) : null}

          {progressionBlocker !== null ? (
            <p
              className="m-0 pt-1 text-right text-[0.8125rem] leading-[1.4] text-[var(--ae-subtle-ink)]"
              role="status"
            >
              {progressionBlocker}
            </p>
          ) : null}

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <div>
              <Button variant="ghost" className={BTN_GHOST_CLASS} onClick={handleBack}>
                ← Back
              </Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {currentAddon === 'custom' ? (
                <Button variant="primary" className={BTN_PRIMARY_CLASS} onClick={moveNext}>
                  {isLastInQueue ? 'Finish Setup →' : 'Continue →'}
                </Button>
              ) : submitState.kind === 'success' ? (
                <>
                  {submitState.response.twilio_webhooks_status === 'error' ? (
                    <Button type="submit" variant="secondary" className={BTN_SECONDARY_CLASS}>
                      Retry Save
                    </Button>
                  ) : null}
                  {progressionBlocker !== null ? (
                    <Button variant="ghost" className={BTN_GHOST_CLASS} onClick={moveNext}>
                      {isLastInQueue ? 'Skip to Finish' : 'Skip App'}
                    </Button>
                  ) : null}
                  <Button
                    variant="primary"
                    className={BTN_PRIMARY_CLASS}
                    disabled={progressionBlocker !== null}
                    onClick={moveNext}
                  >
                    {isLastInQueue ? 'Finish Setup →' : 'Next App →'}
                  </Button>
                </>
              ) : (
                <>
                  <Button variant="ghost" className={BTN_GHOST_CLASS} onClick={moveNext}>
                    {isLastInQueue ? 'Skip to Finish' : 'Skip App'}
                  </Button>
                  <Button
                    type="submit"
                    variant="primary"
                    className={BTN_PRIMARY_CLASS}
                    disabled={submitState.kind === 'submitting' || progressionBlocker !== null}
                  >
                    {submitState.kind === 'submitting'
                      ? 'Saving...'
                      : isLastInQueue
                        ? 'Save & Finish →'
                        : 'Save & Continue →'}
                  </Button>
                </>
              )}
            </div>
          </div>
        </form>
      </Card>
    </section>
  );
}
