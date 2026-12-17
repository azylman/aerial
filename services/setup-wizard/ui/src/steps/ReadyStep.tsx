import { useCallback, useEffect, useRef, useState } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import {
  safeLocalStorageGet,
  safeLocalStorageSet,
  useWizardStore,
} from '../store/wizardStore';
import './addon-ready-steps.css';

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

  const hasClusterCounts = (status?.cluster?.pods_total ?? 0) > 0;
  const isClusterReady = Boolean(
    hasClusterCounts && (status?.cluster?.pods_ready ?? 0) >= (status?.cluster?.pods_total ?? 0),
  );
  const isServicesStarting = hasClusterCounts && !isClusterReady;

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
    if (!isClusterReady && hasClusterCounts) {
      return;
    }
    activatedChannelRef.current = targetChannel;
    void runActivation(targetChannel);
  }, [hasClusterCounts, isClusterReady, runActivation, targetChannel]);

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

  const isFunnelActive = Boolean(
    status?.funnel_fqdn || status?.configured_keys?.['TAILSCALE_AUTHKEY'],
  );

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
  const summaryBadgeClass = isServicesStarting
    ? 'badge badge-info'
    : hasActivationError
      ? 'badge badge-warn'
      : 'badge badge-ok';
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
    <section className="screen-card screen-card-centered" aria-labelledby="step-ready-heading">
      <div className="screen-hero">
        <div className="hero-badge hero-badge-ok" aria-hidden="true">
          {READY_HERO_ICON}
        </div>
        <h1 id="step-ready-heading" className="screen-title">
          {assistantName} is live!
        </h1>
        <p className="screen-subtitle">{subtitleCopy}</p>
      </div>

      <div className="ready-prompts" role="group" aria-label="Try saying">
        <span className="ready-prompts-label">Try saying in Discord</span>
        <div className="ready-prompt-chips">
          {starterPrompts.map((prompt) => (
            <button
              key={prompt}
              type="button"
              className={copiedPrompt === prompt ? 'ready-prompt-chip is-copied' : 'ready-prompt-chip'}
              onClick={() => void handleCopyPrompt(prompt)}
            >
              <span>{copiedPrompt === prompt ? 'Copied!' : prompt}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="ready-cta-group">
        <div className="ready-cta-row">
          {discordAppHref ? (
            <a href={discordAppHref} className="btn btn-primary">
              Open in Discord
            </a>
          ) : (
            <a
              href={discordWebHref}
              target="_blank"
              rel="noopener noreferrer"
              className="btn btn-primary"
            >
              Open Discord
            </a>
          )}
          <a href={resolveConsoleHref(window.location, status?.gateway_port)} className="btn btn-secondary">
            Open Console
          </a>
        </div>
        {discordAppHref ? (
          <a
            href={discordWebHref}
            target="_blank"
            rel="noopener noreferrer"
            className="ready-browser-fallback"
          >
            Open in browser
          </a>
        ) : null}
      </div>

      {combinedError ? (
        <div className="ready-error-row">
          <StatusBanner variant="error" message={combinedError} />
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={handleRetry}
            disabled={introState.kind === 'pending' || routinesState.kind === 'pending'}
          >
            Retry
          </button>
        </div>
      ) : null}

      <div className="ready-summary-panel">
        <div className="ready-summary-header">
          <span className="ready-summary-title">What&apos;s Active</span>
          <span className={summaryBadgeClass}>{summaryBadgeLabel}</span>
        </div>

        <ul className="ready-summary-grid">
          <li className="ready-summary-item">
            <span
              className={
                introState.kind === 'error' ? 'ready-item-check ready-item-check-error' : 'ready-item-check'
              }
              aria-hidden="true"
            >
              {introState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">Discord Bot</span>
              <span className="ready-item-desc">{discordStatusCopy}</span>
            </div>
          </li>

          <li className="ready-summary-item">
            <span className="ready-item-check" aria-hidden="true">
              {ITEM_CHECK_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">AI Engine</span>
              <span className="ready-item-desc">{activeEngineName}</span>
            </div>
          </li>

          <li className="ready-summary-item">
            <span className="ready-item-check" aria-hidden="true">
              {ITEM_CHECK_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">Settings Repository</span>
              <span className="ready-item-desc">Synced with GitHub</span>
            </div>
          </li>

          <li className="ready-summary-item">
            <span
              className={connectedApps.length > 0 ? 'ready-item-check' : 'ready-item-check ready-item-check-muted'}
              aria-hidden="true"
            >
              {connectedApps.length > 0 ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">Connected Apps</span>
              <span className="ready-item-desc">
                {connectedApps.length > 0 ? connectedApps.join(', ') : 'Optional · Add anytime'}
              </span>
            </div>
          </li>

          <li className="ready-summary-item">
            <span
              className={isFunnelActive ? 'ready-item-check' : 'ready-item-check ready-item-check-muted'}
              aria-hidden="true"
            >
              {isFunnelActive ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">Tailscale Funnel</span>
              <span className="ready-item-desc">
                {isFunnelActive ? 'HTTPS webhooks active' : 'Optional · Not configured'}
              </span>
            </div>
          </li>

          <li className="ready-summary-item">
            <span
              className={
                routinesState.kind === 'error' ? 'ready-item-check ready-item-check-error' : 'ready-item-check'
              }
              aria-hidden="true"
            >
              {routinesState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
            </span>
            <div className="ready-item-copy">
              <span className="ready-item-title">Starter Routines</span>
              <span className="ready-item-desc">{routinesStatusCopy}</span>
            </div>
          </li>
        </ul>
      </div>

      <div className="ready-tip-bar">
        <span className="ready-tip-icon" aria-hidden="true">
          {TIP_INFO_ICON}
        </span>
        <span>
          You can customize {assistantName}&apos;s personality and routines anytime—just ask directly in Discord.
        </span>
      </div>

      <div className="ready-footer-links">
        <button
          type="button"
          className="text-link-btn"
          onClick={() => void handleResendIntro()}
          disabled={!targetChannel || introState.kind === 'pending'}
        >
          Resend intro
        </button>
        <span className="ready-footer-sep" aria-hidden="true">
          ·
        </span>
        <button type="button" className="text-link-btn" onClick={() => setStep(6)}>
          Connect more apps
        </button>
        <span className="ready-footer-sep" aria-hidden="true">
          ·
        </span>
        <button type="button" className="text-link-btn" onClick={() => setStep(1)}>
          Re-run setup
        </button>
      </div>
    </section>
  );
}
