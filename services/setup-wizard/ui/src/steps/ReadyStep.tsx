import { Badge, Button, Card } from '@aerial/ui';
import { useCallback, useEffect, useRef, useState } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import {
  safeLocalStorageGet,
  safeLocalStorageSet,
  useWizardStore,
} from '../store/wizardStore';

const READY_ACTIVATED_CHANNEL_KEY = 'aerial-setup-ready-activated-channel';
const SELECTED_ENGINE_KEY = 'aerial-setup-selected-engine';
const DISCORD_SNOWFLAKE_RE = /^\d{17,20}$/;

const ENGINE_DISPLAY_NAMES: Readonly<Record<string, string>> = {
  agy: 'Antigravity',
  claude: 'Claude',
  codex: 'OpenAI Codex',
  gemini: 'Gemini',
  muse: 'Muse',
};

const ENGINE_KEY_TO_NAME: ReadonlyArray<readonly [string, string]> = [
  ['ANTIGRAVITY_OAUTH_TOKEN', 'Antigravity'],
  ['CLAUDE_CODE_OAUTH_TOKEN', 'Claude'],
  ['CODEX_AUTH_JSON', 'OpenAI Codex'],
  ['GEMINI_HARNESS_API_KEY', 'Gemini'],
  ['MUSE_AUTH_JSON', 'Muse'],
];

const ADDON_DISPLAY_NAMES: Readonly<Record<string, string>> = {
  google: 'Google',
  homeassistant: 'Home Assistant',
  cloudflare: 'Cloudflare',
  bluesky: 'Bluesky',
  x: 'X',
  twilio: 'Twilio',
};

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 text-center sm:rounded-[26px] sm:px-[38px] sm:pt-[50px] sm:pb-[38px]';

const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";

const PRIMARY_LINK_CLASS =
  'inline-flex w-full items-center justify-center gap-1.5 rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas! no-underline! shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] transition-[opacity,box-shadow,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:opacity-94 hover:no-underline! hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)] active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:w-auto motion-reduce:transition-none motion-reduce:active:scale-100';

const SECONDARY_LINK_CLASS =
  'inline-flex w-full items-center justify-center gap-1.5 rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-5 py-2.5 text-[0.9rem] font-semibold text-ink! no-underline! transition-[border-color,opacity,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] hover:border-accent/60 hover:no-underline! active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:w-auto motion-reduce:transition-none motion-reduce:active:scale-100';

const ITEM_ICON_BASE =
  'mt-px inline-flex size-[22px] shrink-0 items-center justify-center rounded-full';

const TEXT_LINK_BTN_CLASS =
  'cursor-pointer appearance-none border-0 bg-transparent px-2.5 py-1.5 text-[0.88rem] font-semibold text-ink-muted hover:text-accent disabled:cursor-not-allowed disabled:opacity-55';

type IntroState =
  | { kind: 'idle' }
  | { kind: 'pending' }
  | { kind: 'sent' }
  | { kind: 'error'; message: string };

type RoutinesState =
  | { kind: 'idle' }
  | { kind: 'pending' }
  | { kind: 'active' }
  | { kind: 'error'; message: string };

const READY_HERO_ICON = (
  <svg width="34" height="34" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const ITEM_CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const ITEM_OPTIONAL_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="9" />
  </svg>
);

const ITEM_ERROR_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="9" />
    <path d="M12 8v4" />
    <path d="M12 16h.01" />
  </svg>
);

const TIP_INFO_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="10" />
    <path d="M12 16v-4" />
    <path d="M12 8h.01" />
  </svg>
);

function getErrorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Unexpected error';
}

export function resolveConsoleHref(
  loc: Pick<Location, 'protocol' | 'hostname' | 'port'>,
  gatewayPort?: string,
): string {
  if (loc.port !== '30090') {
    return '/console/';
  }
  const port = gatewayPort?.trim();
  if (port && port !== '80' && port !== '443') {
    return `${loc.protocol}//${loc.hostname}:${port}/console/`;
  }
  return `${loc.protocol}//${loc.hostname}/console/`;
}

export default function ReadyStep() {
  const status = useWizardStore((s) => s.status);
  const apiClient = useWizardStore((s) => s.apiClient);
  const assistantName = useWizardStore((s) => s.assistantName);
  const timezone = useWizardStore((s) => s.timezone);
  const discordChannelId = useWizardStore((s) => s.discordChannelId);
  const discordChannelName = useWizardStore((s) => s.discordChannelName);
  const savedAddons = useWizardStore((s) => s.savedAddons);
  const setStep = useWizardStore((s) => s.setStep);
  const refreshStatus = useWizardStore((s) => s.refreshStatus);

  const targetChannel = discordChannelId.trim();
  const isAlreadyActivated =
    Boolean(targetChannel) && safeLocalStorageGet(READY_ACTIVATED_CHANNEL_KEY) === targetChannel;

  const [introState, setIntroState] = useState<IntroState>(() =>
    isAlreadyActivated ? { kind: 'sent' } : { kind: 'idle' },
  );
  const [routinesState, setRoutinesState] = useState<RoutinesState>(() =>
    isAlreadyActivated ? { kind: 'active' } : { kind: 'idle' },
  );
  const [copiedPrompt, setCopiedPrompt] = useState<string | null>(null);
  const activatedChannelRef = useRef<string | null>(isAlreadyActivated ? targetChannel : null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const normalizedChannelName = discordChannelName.trim().replace(/^#+/, '');
  const channelLabel = normalizedChannelName ? `#${normalizedChannelName}` : '';
  const tz = timezone.trim() || 'America/Los_Angeles';

  const isClusterReady = Boolean(status?.cluster?.all_ready);
  const isServicesStarting = !isClusterReady;

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  const runActivation = useCallback(
    async (channel: string): Promise<void> => {
      setIntroState({ kind: 'pending' });
      setRoutinesState({ kind: 'pending' });

      const [introResult, heartbeatResult, briefResult, weekAheadResult, proactiveResult] = await Promise.allSettled([
        apiClient.runTestTurn(channel),
        apiClient.provisionClusterHeartbeat(channel, tz),
        apiClient.provisionMorningBrief(channel, tz, assistantName),
        apiClient.provisionWeekAhead(channel, tz),
        apiClient.provisionProactiveRoutines(channel, tz),
      ]);

      if (introResult.status === 'fulfilled') {
        setIntroState({ kind: 'sent' });
      } else {
        setIntroState({ kind: 'error', message: getErrorMessage(introResult.reason) });
      }

      const routineErrors: string[] = [];
      if (heartbeatResult.status === 'rejected') {
        routineErrors.push(`Health alerts: ${getErrorMessage(heartbeatResult.reason)}`);
      }
      if (briefResult.status === 'rejected') {
        routineErrors.push(`Morning brief: ${getErrorMessage(briefResult.reason)}`);
      }
      if (weekAheadResult.status === 'rejected') {
        routineErrors.push(`Week ahead: ${getErrorMessage(weekAheadResult.reason)}`);
      }
      if (proactiveResult.status === 'rejected') {
        routineErrors.push(`Proactive routines: ${getErrorMessage(proactiveResult.reason)}`);
      }

      if (routineErrors.length === 0) {
        setRoutinesState({ kind: 'active' });
        if (introResult.status === 'fulfilled') {
          safeLocalStorageSet(READY_ACTIVATED_CHANNEL_KEY, channel);
        }
      } else {
        setRoutinesState({ kind: 'error', message: routineErrors.join(' · ') });
      }
    },
    [apiClient, assistantName, tz],
  );

  useEffect(() => {
    if (!targetChannel || activatedChannelRef.current === targetChannel) {
      return;
    }
    if (safeLocalStorageGet(READY_ACTIVATED_CHANNEL_KEY) === targetChannel) {
      activatedChannelRef.current = targetChannel;
      setIntroState({ kind: 'sent' });
      setRoutinesState({ kind: 'active' });
      return;
    }
    if (!isClusterReady) {
      return;
    }
    activatedChannelRef.current = targetChannel;
    void runActivation(targetChannel);
  }, [isClusterReady, runActivation, targetChannel]);

  async function handleResendIntro(): Promise<void> {
    if (!targetChannel) return;
    setIntroState({ kind: 'pending' });
    try {
      await apiClient.runTestTurn(targetChannel);
      setIntroState({ kind: 'sent' });
    } catch (err: unknown) {
      setIntroState({ kind: 'error', message: getErrorMessage(err) });
    }
  }

  function handleRetry(): void {
    if (!targetChannel) return;
    void runActivation(targetChannel);
  }

  const guildId = status?.discord_channel?.guild_id?.trim() ?? '';
  const hasValidDeepLink =
    DISCORD_SNOWFLAKE_RE.test(guildId) && DISCORD_SNOWFLAKE_RE.test(targetChannel);
  const discordAppHref = hasValidDeepLink
    ? `discord://discord.com/channels/${guildId}/${targetChannel}`
    : null;
  const discordWebHref = hasValidDeepLink
    ? `https://discord.com/channels/${guildId}/${targetChannel}`
    : 'https://discord.com/channels/@me';

  const hasTailscaleFunnel = Boolean(
    status?.funnel_fqdn || status?.configured_keys?.['TAILSCALE_AUTHKEY'],
  );
  const hasCloudflared = Boolean(status?.configured_keys?.['CLOUDFLARED_TUNNEL_TOKEN']);
  const isFunnelActive = hasTailscaleFunnel || hasCloudflared;
  const publicWebhookLabel =
    hasCloudflared && !hasTailscaleFunnel ? 'Cloudflare Tunnel' : 'Tailscale Funnel';

  const configuredKeys = status?.configured_keys ?? {};
  const storedEngineId = safeLocalStorageGet(SELECTED_ENGINE_KEY)?.trim() ?? '';
  const activeEngineName =
    ENGINE_DISPLAY_NAMES[storedEngineId] ??
    ENGINE_KEY_TO_NAME.find(([k]) => Boolean(configuredKeys[k]))?.[1] ??
    'Configured';

  const hasBlueskyKey = Object.entries(configuredKeys).some(
    ([k, v]) => v && k.startsWith('BSKY_') && k.endsWith('_APP_PASSWORD'),
  );
  const addonActiveFlags: ReadonlyArray<readonly [string, boolean]> = [
    ['google', Boolean(savedAddons['google'] || configuredKeys['GOOGLE_OAUTH_CLIENT_SECRET'] || status?.google_oauth_connected)],
    ['homeassistant', Boolean(savedAddons['homeassistant'] || configuredKeys['HA_TOKEN'])],
    ['cloudflare', Boolean(savedAddons['cloudflare'] || configuredKeys['CLOUDFLARE_MCP_TOKEN'])],
    ['bluesky', Boolean(savedAddons['bluesky'] || hasBlueskyKey)],
    ['x', Boolean(savedAddons['x'] || configuredKeys['X_OAUTH_CLIENT_SECRET'])],
    ['twilio', Boolean(savedAddons['twilio'] || configuredKeys['TWILIO_AUTH_TOKEN'])],
  ];
  const connectedApps = addonActiveFlags
    .filter(([, active]) => active)
    .map(([id]) => ADDON_DISPLAY_NAMES[id]!);

  const thirdPrompt = connectedApps.includes('Google')
    ? 'Check my calendar for today'
    : 'Give me a quick morning briefing';
  const starterPrompts: string[] = [
    `Hey ${assistantName}, what can you help me with?`,
    'Set a reminder for tomorrow at 9 AM',
    thirdPrompt,
  ];

  async function handleCopyPrompt(prompt: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(prompt);
      setCopiedPrompt(prompt);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = setTimeout(() => {
        copyTimerRef.current = null;
        setCopiedPrompt(null);
      }, 1500);
    } catch {
      // Clipboard write may be rejected in restricted contexts.
    }
  }

  useEffect(() => {
    if (!isServicesStarting) return;
    let timerId: ReturnType<typeof setInterval> | null = null;

    function startPolling() {
      if (timerId !== null || document.hidden) return;
      timerId = setInterval(() => {
        void refreshStatus();
      }, 4000);
    }

    function stopPolling() {
      if (timerId !== null) {
        clearInterval(timerId);
        timerId = null;
      }
    }

    function handleVisibilityChange() {
      if (document.hidden) {
        stopPolling();
      } else {
        void refreshStatus();
        startPolling();
      }
    }

    startPolling();
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      stopPolling();
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [isServicesStarting, refreshStatus]);

  const errorParts: string[] = [];
  if (introState.kind === 'error') {
    errorParts.push(`Intro message: ${introState.message}`);
  }
  if (routinesState.kind === 'error') {
    errorParts.push(routinesState.message);
  }
  const combinedError = errorParts.join(' · ');
  const hasActivationError = introState.kind === 'error' || routinesState.kind === 'error';
  const summaryBadgeTone = isServicesStarting ? 'info' : hasActivationError ? 'warn' : 'ok';
  const summaryBadgeClass = isServicesStarting
    ? 'badge-info border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-info'
    : hasActivationError
      ? 'badge-warn border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-warn'
      : "badge-ok gap-[5px] border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-ok before:size-1.5 before:shrink-0 before:rounded-full before:bg-ok before:content-['']";
  const summaryBadgeLabel = isServicesStarting
    ? 'Services starting'
    : hasActivationError
      ? 'Needs attention'
      : 'All systems ready';

  const discordStatusCopy =
    introState.kind === 'sent'
      ? `${channelLabel || 'Connected'} · Intro sent`
      : introState.kind === 'error'
        ? `${channelLabel || 'Connected'} · Intro failed`
        : isServicesStarting
          ? `${channelLabel || 'Connected'} · Waiting for services…`
          : targetChannel
            ? `${channelLabel || 'Connected'} · Sending intro...`
            : 'Connected';

  const routinesStatusCopy =
    routinesState.kind === 'active'
      ? 'Health alerts, briefs & proactive routines'
      : routinesState.kind === 'error'
        ? 'Activation failed'
        : isServicesStarting
          ? 'Waiting for services…'
          : 'Activating...';

  const targetChannelLabel = channelLabel || 'your default Discord channel';
  const subtitleCopy =
    introState.kind === 'sent' || !targetChannel
      ? `We sent an intro message to ${targetChannelLabel}. Head over to Discord to start chatting, or close this window anytime.`
      : introState.kind === 'error'
        ? `Setup is complete, though the intro message to ${targetChannelLabel} failed to send. You can retry below or head straight to Discord.`
        : isServicesStarting
          ? `Services are finishing startup. We’ll send an intro message to ${targetChannelLabel} automatically once everything is online.`
          : `Sending an intro message to ${targetChannelLabel}… Head over to Discord to start chatting, or close this window anytime.`;

  return (
    <section aria-labelledby="step-ready-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <div
            className="mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] bg-ok/14 text-ok"
            aria-hidden="true"
          >
            {READY_HERO_ICON}
          </div>
          <h1 id="step-ready-heading" className={HERO_TITLE_CLASS}>
            {assistantName} is live!
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            {subtitleCopy}
          </p>
        </div>

        <div className="flex w-full flex-col items-center gap-2" role="group" aria-label="Try saying">
          <span className="text-[0.78rem] font-semibold text-[var(--ae-subtle-ink)]">
            Try saying in Discord
          </span>
          <div className="flex w-full flex-wrap justify-center gap-2">
            {starterPrompts.map((prompt) => (
              <button
                key={prompt}
                type="button"
                className={`cursor-pointer appearance-none rounded-full border-[0.5px] px-3 py-1.5 text-[0.8rem] leading-[1.3] transition-[border-color,background-color,color,transform] duration-[180ms] ease-[cubic-bezier(0.22,1,0.36,1)] active:not-disabled:scale-[0.97] motion-reduce:transition-none motion-reduce:active:scale-100 ${
                  copiedPrompt === prompt
                    ? 'border-ok/50 bg-ok/14 text-ok'
                    : 'border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] text-ink hover:border-accent/55'
                }`}
                onClick={() => void handleCopyPrompt(prompt)}
              >
                <span>{copiedPrompt === prompt ? 'Copied!' : prompt}</span>
              </button>
            ))}
          </div>
        </div>

        <div className="flex w-full flex-col items-center gap-2">
          <div className="flex w-full flex-col flex-wrap items-center justify-center gap-3 sm:flex-row">
            {discordAppHref ? (
              <a href={discordAppHref} className={PRIMARY_LINK_CLASS}>
                Open in Discord
              </a>
            ) : (
              <a
                href={discordWebHref}
                target="_blank"
                rel="noopener noreferrer"
                className={PRIMARY_LINK_CLASS}
              >
                Open Discord
              </a>
            )}
            <a
              href={resolveConsoleHref(window.location, status?.gateway_port)}
              className={SECONDARY_LINK_CLASS}
            >
              Open Console
            </a>
          </div>
          {discordAppHref ? (
            <a
              href={discordWebHref}
              target="_blank"
              rel="noopener noreferrer"
              className="text-[0.8rem] font-medium text-[var(--ae-subtle-ink)]! underline! underline-offset-2 transition-[opacity] duration-150 ease-out hover:text-ink! hover:opacity-90 motion-reduce:transition-none"
            >
              Open in browser
            </a>
          ) : null}
        </div>

        {combinedError ? (
          <div className="flex w-full flex-col items-center gap-2.5 text-left">
            <StatusBanner variant="error" message={combinedError} />
            <Button
              variant="secondary"
              size="sm"
              className="rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-3.5 text-[0.8rem] font-semibold text-ink hover:border-accent/60"
              onClick={handleRetry}
              disabled={introState.kind === 'pending' || routinesState.kind === 'pending'}
            >
              Retry
            </Button>
          </div>
        ) : null}

        <div className="flex w-full flex-col gap-3.5 rounded-2xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-[18px] py-4 text-left">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <span className="text-[0.875rem] font-semibold tracking-[-0.015em] text-ink">
              What&apos;s Active
            </span>
            <Badge tone={summaryBadgeTone} size="sm" className={summaryBadgeClass}>
              {summaryBadgeLabel}
            </Badge>
          </div>

          <ul className="m-0 grid list-none grid-cols-1 gap-x-4 gap-y-3 p-0 sm:grid-cols-2">
            <li className="flex min-w-0 items-start gap-2.5">
              <span
                className={
                  introState.kind === 'error'
                    ? `ready-item-check-error ${ITEM_ICON_BASE} bg-danger/16 text-danger`
                    : `${ITEM_ICON_BASE} bg-ok/16 text-ok`
                }
                aria-hidden="true"
              >
                {introState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">Discord Bot</span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  {discordStatusCopy}
                </span>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <span className={`${ITEM_ICON_BASE} bg-ok/16 text-ok`} aria-hidden="true">
                {ITEM_CHECK_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">AI Engine</span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  {activeEngineName}
                </span>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <span className={`${ITEM_ICON_BASE} bg-ok/16 text-ok`} aria-hidden="true">
                {ITEM_CHECK_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">
                  Settings Repository
                </span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  Synced with GitHub
                </span>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <span
                className={
                  connectedApps.length > 0
                    ? `${ITEM_ICON_BASE} bg-ok/16 text-ok`
                    : `${ITEM_ICON_BASE} bg-ink-muted/14 text-ink-muted`
                }
                aria-hidden="true"
              >
                {connectedApps.length > 0 ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">
                  Connected Apps
                </span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  {connectedApps.length > 0 ? connectedApps.join(', ') : 'Optional · Add anytime'}
                </span>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <span
                className={
                  isFunnelActive
                    ? `${ITEM_ICON_BASE} bg-ok/16 text-ok`
                    : `${ITEM_ICON_BASE} bg-ink-muted/14 text-ink-muted`
                }
                aria-hidden="true"
              >
                {isFunnelActive ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">
                  {publicWebhookLabel}
                </span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  {isFunnelActive ? 'HTTPS webhooks active' : 'Optional · Not configured'}
                </span>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <span
                className={
                  routinesState.kind === 'error'
                    ? `ready-item-check-error ${ITEM_ICON_BASE} bg-danger/16 text-danger`
                    : `${ITEM_ICON_BASE} bg-ok/16 text-ok`
                }
                aria-hidden="true"
              >
                {routinesState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
              </span>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-[0.84rem] leading-[1.3] font-semibold text-ink">
                  Starter Routines
                </span>
                <span className="break-words text-[0.78rem] leading-[1.35] text-[var(--ae-subtle-ink)]">
                  {routinesStatusCopy}
                </span>
              </div>
            </li>
          </ul>
        </div>

        <div className="ready-tip-bar flex w-full items-center gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-accent bg-accent/8 px-3.5 py-2.5 text-left text-[0.8125rem] leading-[1.4] text-[var(--ae-subtle-ink)]">
          <span className="inline-flex shrink-0 items-center justify-center text-accent" aria-hidden="true">
            {TIP_INFO_ICON}
          </span>
          <span>
            You can customize {assistantName}&apos;s personality and routines anytime—just ask directly in Discord.
          </span>
        </div>

        <div className="flex flex-wrap items-center justify-center gap-x-2.5 gap-y-2 text-[0.82rem] text-[var(--ae-subtle-ink)]">
          <button
            type="button"
            className={TEXT_LINK_BTN_CLASS}
            onClick={() => void handleResendIntro()}
            disabled={!targetChannel || introState.kind === 'pending'}
          >
            Resend intro
          </button>
          <span className="opacity-50" aria-hidden="true">
            ·
          </span>
          <button type="button" className={TEXT_LINK_BTN_CLASS} onClick={() => setStep(6)}>
            Connect more apps
          </button>
          <span className="opacity-50" aria-hidden="true">
            ·
          </span>
          <button type="button" className={TEXT_LINK_BTN_CLASS} onClick={() => setStep(1)}>
            Re-run setup
          </button>
        </div>
      </Card>
    </section>
  );
}
