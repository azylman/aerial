import { useCallback, useEffect, useRef, useState } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import {
  safeLocalStorageGet,
  safeLocalStorageSet,
  useWizardStore,
} from '../store/wizardStore';
import './addon-ready-steps.css';

const READY_ACTIVATED_CHANNEL_KEY = 'aerial-setup-ready-activated-channel';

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
  <svg width="34" height="34" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const ITEM_CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round">
    <path d="M20 6L9 17l-5-5" />
  </svg>
);

const ITEM_OPTIONAL_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="12" cy="12" r="9" />
  </svg>
);

const ITEM_ERROR_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="12" cy="12" r="9" />
    <path d="M12 8v4" />
    <path d="M12 16h.01" />
  </svg>
);

const TIP_INFO_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="12" cy="12" r="10" />
    <path d="M12 16v-4" />
    <path d="M12 8h.01" />
  </svg>
);

function getErrorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Unexpected error';
}

export default function ReadyStep() {
  const status = useWizardStore((s) => s.status);
  const apiClient = useWizardStore((s) => s.apiClient);
  const assistantName = useWizardStore((s) => s.assistantName);
  const timezone = useWizardStore((s) => s.timezone);
  const discordChannelId = useWizardStore((s) => s.discordChannelId);
  const discordChannelName = useWizardStore((s) => s.discordChannelName);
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
  const activatedChannelRef = useRef<string | null>(isAlreadyActivated ? targetChannel : null);
  const normalizedChannelName = discordChannelName.trim().replace(/^#+/, '');
  const channelLabel = normalizedChannelName ? `#${normalizedChannelName}` : '';
  const tz = timezone.trim() || 'America/Los_Angeles';

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  const runActivation = useCallback(
    async (channel: string): Promise<void> => {
      setIntroState({ kind: 'pending' });
      setRoutinesState({ kind: 'pending' });

      const [introResult, heartbeatResult, briefResult] = await Promise.allSettled([
        apiClient.runTestTurn(channel),
        apiClient.provisionClusterHeartbeat(channel, tz),
        apiClient.provisionMorningBrief(channel, tz, assistantName),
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
    activatedChannelRef.current = targetChannel;
    if (safeLocalStorageGet(READY_ACTIVATED_CHANNEL_KEY) === targetChannel) {
      setIntroState({ kind: 'sent' });
      setRoutinesState({ kind: 'active' });
      return;
    }
    void runActivation(targetChannel);
  }, [runActivation, targetChannel]);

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
  const discordHref =
    guildId && targetChannel
      ? `https://discord.com/channels/${guildId}/${targetChannel}`
      : 'https://discord.com/channels/@me';

  const hasClusterCounts = (status?.cluster?.pods_total ?? 0) > 0;
  const isClusterReady = Boolean(
    hasClusterCounts && (status?.cluster?.pods_ready ?? 0) >= (status?.cluster?.pods_total ?? 0),
  );
  const isServicesStarting = hasClusterCounts && !isClusterReady;
  const isFunnelActive = Boolean(
    status?.funnel_fqdn || status?.configured_keys?.['TAILSCALE_AUTHKEY'],
  );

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
        : targetChannel
          ? `${channelLabel || 'Connected'} · Sending intro...`
          : 'Connected';

  const routinesStatusCopy =
    routinesState.kind === 'active'
      ? 'Health alerts + 8 AM brief'
      : routinesState.kind === 'error'
        ? 'Activation failed'
        : 'Activating...';

  const targetChannelLabel = channelLabel || 'your default Discord channel';
  const subtitleCopy =
    introState.kind === 'sent' || !targetChannel
      ? `We sent an intro message to ${targetChannelLabel}. Head over to Discord to start chatting, or close this window anytime.`
      : introState.kind === 'error'
        ? `Setup is complete, though the intro message to ${targetChannelLabel} failed to send. You can retry below or head straight to Discord.`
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

      <div className="ready-cta-row">
        <a
          href={discordHref}
          target="_blank"
          rel="noopener noreferrer"
          className="btn btn-primary"
        >
          {channelLabel ? `Open ${channelLabel} in Discord` : 'Open Discord'}
        </a>
        <a href="/console/" className="btn btn-secondary">
          Open Console
        </a>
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
              <span className="ready-item-title">Config Repo</span>
              <span className="ready-item-desc">Synced with GitHub</span>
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
          Want to tweak routines or tone later? Just tell {assistantName} directly in Discord.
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
