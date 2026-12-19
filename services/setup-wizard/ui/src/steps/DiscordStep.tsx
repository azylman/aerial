import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type FormEvent,
} from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { DiscordBotIdentity, DiscordChannelInfo } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';
import './core-steps.css';

const DISCORD_SNOWFLAKE_RE = /^\d{17,20}$/;
const DISCORD_BOT_TOKEN_RE = /^[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{20,}$/;

type ChannelLookupState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'resolved'; name: string; guildName?: string }
  | { kind: 'error' };

const CHAT_HERO_ICON = (
  <svg
    width="30"
    height="30"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
  </svg>
);

const CHECK_HERO_ICON = (
  <svg
    width="30"
    height="30"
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

const STRIP_CHECK_ICON = (
  <svg
    width="15"
    height="15"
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

const CHECKLIST_WARN_ICON = (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <circle cx="12" cy="12" r="9" />
    <path d="M12 8v4" />
    <path d="M12 16h.01" />
  </svg>
);

const CHECKLIST_PENDING_ICON = (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.75"
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden="true"
  >
    <circle cx="12" cy="12" r="9" />
  </svg>
);

export default function DiscordStep() {
  const {
    status,
    assistantName,
    discordChannelId,
    apiClient,
    setAvatarUrl,
    setAssistantName,
    setDiscordChannelId,
    setDiscordChannelName,
    setDiscordChannel,
    setStep,
  } = useWizardStore(
    useShallow((s) => ({
      status: s.status,
      assistantName: s.assistantName,
      discordChannelId: s.discordChannelId,
      apiClient: s.apiClient,
      setAvatarUrl: s.setAvatarUrl,
      setAssistantName: s.setAssistantName,
      setDiscordChannelId: s.setDiscordChannelId,
      setDiscordChannelName: s.setDiscordChannelName,
      setDiscordChannel: s.setDiscordChannel,
      setStep: s.setStep,
    })),
  );

  const [tokenInput, setTokenInput] = useState('');
  const [verifying, setVerifying] = useState(false);
  const [intentChecking, setIntentChecking] = useState(false);
  const [verifiedBot, setVerifiedBot] = useState<DiscordBotIdentity | null>(null);
  const [feedback, setFeedback] = useState<BannerState | null>(null);
  const [channelLookup, setChannelLookup] = useState<ChannelLookupState>({ kind: 'idle' });
  const [lookupNonce, setLookupNonce] = useState(0);
  const [channelEditorOpen, setChannelEditorOpen] = useState(false);
  const [savingChannel, setSavingChannel] = useState(false);
  const [availableChannels, setAvailableChannels] = useState<DiscordChannelInfo[]>([]);
  const [channelsLoading, setChannelsLoading] = useState(false);
  const [channelsLoaded, setChannelsLoaded] = useState(false);
  const [channelsNonce, setChannelsNonce] = useState(0);
  const verifySeqRef = useRef(0);
  const verifyingRef = useRef(false);
  const recheckSeqRef = useRef(0);
  const intentInFlightRef = useRef(false);
  const persistChannelSeqRef = useRef(0);
  const lastAttemptedTokenRef = useRef('');
  const lastResolvedRef = useRef<{ id: string; nonce: number } | null>(null);

  const isFirstBoot = status?.mode !== 'day2';
  const activeBot = verifiedBot ?? status?.discord_bot ?? null;
  const isConfigured = Boolean(status?.configured_keys?.['DISCORD_BOT_TOKEN'] || activeBot);
  const isIntentDisabled = activeBot?.message_content_intent === false;
  const intentPortalUrl = activeBot?.id
    ? `https://discord.com/developers/applications/${encodeURIComponent(activeBot.id)}/bot`
    : 'https://discord.com/developers/applications';
  const trimmedChannelId = discordChannelId.trim();
  const hasChannelId = trimmedChannelId.length > 0;
  const hasValidChannelId = DISCORD_SNOWFLAKE_RE.test(trimmedChannelId);
  const serverChannelName =
    status?.discord_channel && status.discord_channel.id.trim() === trimmedChannelId
      ? status.discord_channel.name.trim().replace(/^#+/, '')
      : '';
  const serverGuildName =
    status?.discord_channel && status.discord_channel.id.trim() === trimmedChannelId
      ? status.discord_channel.guild_name?.trim() || ''
      : '';
  const resolvedChannel =
    channelLookup.kind === 'resolved'
      ? channelLookup
      : channelLookup.kind === 'idle' && isConfigured && hasValidChannelId && serverChannelName
        ? {
            kind: 'resolved' as const,
            name: serverChannelName,
            ...(serverGuildName ? { guildName: serverGuildName } : {}),
          }
        : null;
  const botName = activeBot?.global_name || activeBot?.username || assistantName;
  const canContinue = isConfigured && hasValidChannelId && resolvedChannel !== null;
  const continueTitle = !isConfigured
    ? 'Verify your Discord bot token to continue'
    : !hasChannelId
      ? 'Enter a default Discord Channel ID to continue'
      : !hasValidChannelId
        ? 'Enter a valid 17–20 digit Discord Channel ID to continue'
        : channelLookup.kind === 'loading'
          ? 'Verifying bot access to this channel…'
          : resolvedChannel === null
            ? 'Invite the bot to this channel and verify access to continue'
            : undefined;

  const applyResolvedChannel = useCallback(
    (info: DiscordChannelInfo, fallbackId: string, nonce: number) => {
      const cleanName = info.name.trim().replace(/^#+/, '');
      const guildName = info.guild_name?.trim() || undefined;
      lastResolvedRef.current = { id: fallbackId, nonce };
      setDiscordChannel({
        id: info.id || fallbackId,
        name: cleanName,
        ...(info.guild_id ? { guild_id: info.guild_id } : {}),
        ...(guildName ? { guild_name: guildName } : {}),
      });
      setChannelLookup({
        kind: 'resolved',
        name: cleanName,
        ...(guildName ? { guildName } : {}),
      });
    },
    [setDiscordChannel],
  );

  useEffect(() => {
    if (!isConfigured || !hasValidChannelId) {
      lastResolvedRef.current = null;
      setChannelLookup({ kind: 'idle' });
      return;
    }

    if (
      lastResolvedRef.current?.id === trimmedChannelId &&
      lastResolvedRef.current?.nonce === lookupNonce
    ) {
      return;
    }

    if (serverChannelName && lookupNonce === 0) {
      lastResolvedRef.current = { id: trimmedChannelId, nonce: lookupNonce };
      setChannelLookup({
        kind: 'resolved',
        name: serverChannelName,
        ...(serverGuildName ? { guildName: serverGuildName } : {}),
      });
      return;
    }

    let cancelled = false;
    setChannelLookup({ kind: 'loading' });

    const timer = setTimeout(() => {
      void apiClient
        .resolveDiscordChannel(trimmedChannelId)
        .then((info) => {
          if (cancelled) return;
          applyResolvedChannel(info, trimmedChannelId, lookupNonce);
        })
        .catch(() => {
          if (cancelled) return;
          setDiscordChannelName('');
          setChannelLookup({ kind: 'error' });
        });
    }, 300);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [
    isConfigured,
    hasValidChannelId,
    trimmedChannelId,
    activeBot?.id,
    lookupNonce,
    serverChannelName,
    serverGuildName,
    apiClient,
    setDiscordChannelName,
    applyResolvedChannel,
  ]);

  useEffect(() => {
    if (!isConfigured || !hasValidChannelId || channelLookup.kind !== 'error') {
      return;
    }
    const handleFocus = () => {
      setLookupNonce((n) => n + 1);
    };
    window.addEventListener('focus', handleFocus);
    return () => {
      window.removeEventListener('focus', handleFocus);
    };
  }, [isConfigured, hasValidChannelId, channelLookup.kind]);

  useEffect(() => {
    if (!isConfigured) {
      return;
    }
    const controller = new AbortController();
    setChannelsLoading(true);
    void apiClient
      .listDiscordChannels(controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        setAvailableChannels(res.channels);
        setChannelsLoaded(true);
        setChannelsLoading(false);
      })
      .catch(() => {
        if (controller.signal.aborted) return;
        setChannelsLoading(false);
      });
    return () => {
      controller.abort();
    };
  }, [isConfigured, activeBot?.id, channelsNonce, apiClient]);

  const recheckIntent = useCallback(async () => {
    if (intentInFlightRef.current || verifyingRef.current) {
      return;
    }
    intentInFlightRef.current = true;
    const startVerifySeq = verifySeqRef.current;
    const recheckSeq = ++recheckSeqRef.current;
    setIntentChecking(true);
    try {
      const bot = await apiClient.verifyDiscord('');
      if (verifySeqRef.current !== startVerifySeq || recheckSeqRef.current !== recheckSeq) {
        return;
      }
      setVerifiedBot(bot);
      useWizardStore.setState((prev) => ({
        status: {
          ...(prev.status as NonNullable<typeof prev.status>),
          discord_bot: bot,
        },
      }));
    } catch {
      // Keep existing bot identity and warning state on transient recheck failure.
    } finally {
      intentInFlightRef.current = false;
      setIntentChecking(false);
    }
  }, [apiClient]);

  useEffect(() => {
    if (!isConfigured) {
      return;
    }
    let timer: ReturnType<typeof setTimeout> | null = null;
    const scheduleRefresh = () => {
      if (document.hidden) {
        return;
      }
      if (timer !== null) {
        clearTimeout(timer);
      }
      timer = setTimeout(() => {
        timer = null;
        setChannelsNonce((n) => n + 1);
        if (isIntentDisabled) {
          void recheckIntent();
        }
      }, 150);
    };
    window.addEventListener('focus', scheduleRefresh);
    document.addEventListener('visibilitychange', scheduleRefresh);
    return () => {
      if (timer !== null) {
        clearTimeout(timer);
      }
      window.removeEventListener('focus', scheduleRefresh);
      document.removeEventListener('visibilitychange', scheduleRefresh);
    };
  }, [isConfigured, isIntentDisabled, recheckIntent]);

  const channelGroups = useMemo(() => {
    const groups: { guildName: string; channels: DiscordChannelInfo[] }[] = [];
    const byGuild = new Map<string, DiscordChannelInfo[]>();
    for (const ch of availableChannels) {
      const g = ch.guild_name?.trim() || 'Server';
      let list = byGuild.get(g);
      if (!list) {
        list = [];
        byGuild.set(g, list);
        groups.push({ guildName: g, channels: list });
      }
      list.push(ch);
    }
    return groups;
  }, [availableChannels]);

  const persistChannel = useCallback(
    async (channelId: string, closeOnSuccess: boolean) => {
      const trimmed = channelId.trim();
      const seq = ++persistChannelSeqRef.current;
      setSavingChannel(true);
      setFeedback(null);
      try {
        const info = await apiClient.saveDiscordChannel(trimmed);
        if (persistChannelSeqRef.current !== seq) return;
        applyResolvedChannel(info, trimmed, lookupNonce);
        if (closeOnSuccess) {
          setChannelEditorOpen(false);
        }
      } catch (err: unknown) {
        if (persistChannelSeqRef.current !== seq) return;
        setFeedback({
          variant: 'error',
          message: err instanceof Error ? err.message : 'Unable to save default Discord channel.',
        });
      } finally {
        if (persistChannelSeqRef.current === seq) {
          setSavingChannel(false);
        }
      }
    },
    [apiClient, lookupNonce, applyResolvedChannel],
  );

  const verifyToken = useCallback(
    async (rawToken: string) => {
      const trimmed = rawToken.trim();
      if (!trimmed) {
        setFeedback({ variant: 'error', message: 'Please paste your Discord bot token.' });
        return;
      }

      lastAttemptedTokenRef.current = trimmed;
      const seq = ++verifySeqRef.current;
      verifyingRef.current = true;
      setVerifying(true);
      setFeedback(null);
      try {
        const bot = await apiClient.verifyDiscord(trimmed, { confirmReplace: isConfigured });
        if (verifySeqRef.current !== seq) return;
        setVerifiedBot(bot);
        setTokenInput('');
        lastAttemptedTokenRef.current = '';
        if (bot.avatar_url) {
          setAvatarUrl(bot.avatar_url);
        }
        if (bot.suggested_name && assistantName === 'Aerial') {
          setAssistantName(bot.suggested_name);
        }
        useWizardStore.setState((prev) => ({
          completedSteps: { ...prev.completedSteps, 2: true },
          status: {
            ...(prev.status ?? { mode: 'first_boot' as const }),
            discord_bot: bot,
            configured_keys: {
              ...prev.status?.configured_keys,
              DISCORD_BOT_TOKEN: true,
            },
          },
        }));
      } catch (err: unknown) {
        if (verifySeqRef.current !== seq) return;
        setFeedback({ variant: 'error', message: (err as Error).message });
      } finally {
        if (verifySeqRef.current === seq) {
          verifyingRef.current = false;
          setVerifying(false);
        }
      }
    },
    [apiClient, assistantName, isConfigured, setAssistantName, setAvatarUrl],
  );

  useEffect(() => {
    const trimmed = tokenInput.trim();
    if (!trimmed || !DISCORD_BOT_TOKEN_RE.test(trimmed)) {
      return;
    }
    if (lastAttemptedTokenRef.current === trimmed) {
      return;
    }
    const timer = setTimeout(() => {
      void verifyToken(trimmed);
    }, 300);
    return () => {
      clearTimeout(timer);
    };
  }, [tokenInput, verifyToken]);

  async function handleVerify(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    await verifyToken(tokenInput);
  }

  function handleTokenPaste(e: ClipboardEvent<HTMLInputElement>) {
    const pasted = e.clipboardData.getData('text');
    if (!pasted.trim()) {
      return;
    }
    e.preventDefault();
    setTokenInput(pasted);
    void verifyToken(pasted);
  }

  const tokenForm = (
    <form className={isConfigured ? 'manual-paste-body' : undefined} onSubmit={(e) => void handleVerify(e)}>
      <div className="field">
        <div className="field-label-row">
          <label htmlFor="discord-token-input">Discord Bot Token</label>
          <div className="label-badges">
            <span className="hint-chip">Saved securely</span>
            {isConfigured ? <span className="badge badge-ok">Configured</span> : null}
          </div>
        </div>
        <div className="input-action-row">
          <input
            id="discord-token-input"
            type="password"
            value={tokenInput}
            onChange={(e) => {
              lastAttemptedTokenRef.current = '';
              setTokenInput(e.target.value);
            }}
            onPaste={handleTokenPaste}
            placeholder={isConfigured ? 'Paste a new Discord bot token' : 'Paste your Discord bot token'}
            autoComplete="off"
          />
          <button type="submit" className="btn btn-secondary" disabled={verifying}>
            {verifying ? 'Verifying…' : 'Verify'}
          </button>
        </div>
      </div>
    </form>
  );

  const manualChannelInput = (
    <>
      <div className="field-label-row">
        <label htmlFor="discord-channel-id">Default Discord Channel ID</label>
        <span className="hint-chip">Required</span>
      </div>
      <div className="input-action-row">
        <input
          id="discord-channel-id"
          type="text"
          inputMode="numeric"
          required
          value={discordChannelId}
          onChange={(e) => setDiscordChannelId(e.target.value)}
          placeholder="123456789012345678"
          autoComplete="off"
        />
        <button
          type="button"
          className="btn btn-secondary"
          disabled={!hasValidChannelId || savingChannel}
          onClick={() => void persistChannel(trimmedChannelId, isFirstBoot)}
        >
          {savingChannel ? 'Saving…' : 'Save'}
        </button>
      </div>
    </>
  );

  const hasChannelOptions = isConfigured && availableChannels.length > 0;
  const selectedPickerValue = availableChannels.some((ch) => ch.id === trimmedChannelId)
    ? trimmedChannelId
    : '';

  const isDiscordReady = isConfigured && !isIntentDisabled && resolvedChannel !== null;
  const heroHeading = isDiscordReady
    ? 'Discord Connected'
    : isConfigured
      ? 'Finish Discord Setup'
      : 'Connect Discord';
  const heroSubtitle = isDiscordReady
    ? 'Your Discord bot is connected and ready to reply in your server.'
    : isConfigured
      ? isIntentDisabled && resolvedChannel === null
        ? 'Enable Message Content Intent and pick a default channel so your bot can reply in your server.'
        : isIntentDisabled
          ? 'Enable Message Content Intent in the Discord Developer Portal so your bot can read messages.'
          : 'Choose a default Discord channel so your assistant knows where to reply and send alerts.'
      : 'Paste your Discord bot token so your assistant can join your server and reply to messages.';

  const readinessChecklist = (
    <ul className="discord-readiness-list" aria-label="Discord setup readiness">
      <li className="discord-readiness-item" data-state="done">
        <span className="discord-readiness-icon" aria-hidden="true">
          {STRIP_CHECK_ICON}
        </span>
        <span className="discord-readiness-label">Bot connected</span>
      </li>
      <li className="discord-readiness-item" data-state={isIntentDisabled ? 'warn' : 'done'}>
        <span className="discord-readiness-icon" aria-hidden="true">
          {isIntentDisabled ? CHECKLIST_WARN_ICON : STRIP_CHECK_ICON}
        </span>
        <span className="discord-readiness-label">
          {isIntentDisabled ? 'Message Content Intent disabled' : 'Message Content Intent enabled'}
        </span>
        {isIntentDisabled ? (
          <>
            <div className="discord-readiness-actions">
              <a
                href={intentPortalUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="discord-readiness-action"
              >
                Enable in Developer Portal ↗
              </a>
              <button
                type="button"
                className="btn btn-sm btn-secondary"
                disabled={intentChecking || verifying}
                onClick={() => void recheckIntent()}
              >
                {intentChecking ? 'Checking…' : 'Recheck'}
              </button>
            </div>
            <p className="discord-readiness-hint">
              Toggle Message Content Intent on, click <strong>Save Changes</strong>, then return here.
            </p>
          </>
        ) : null}
      </li>
      <li className="discord-readiness-item" data-state={resolvedChannel !== null ? 'done' : 'pending'}>
        <span className="discord-readiness-icon" aria-hidden="true">
          {resolvedChannel !== null ? STRIP_CHECK_ICON : CHECKLIST_PENDING_ICON}
        </span>
        <span className="discord-readiness-label">
          {resolvedChannel !== null
            ? `Default channel selected (#${resolvedChannel.name})`
            : 'Default channel selected'}
        </span>
      </li>
    </ul>
  );

  const channelField = (
    <div className="field">
      {hasChannelOptions ? (
        <>
          <div className="field-label-row">
            <label htmlFor="discord-channel-select">Default Discord Channel</label>
            <span className="hint-chip">Required</span>
          </div>
          <div className="input-action-row">
            <select
              id="discord-channel-select"
              value={selectedPickerValue}
              onChange={(e) => {
                if (e.target.value) {
                  const picked = availableChannels.find((ch) => ch.id === e.target.value);
                  if (picked) {
                    setDiscordChannel(picked);
                  } else {
                    setDiscordChannelId(e.target.value);
                  }
                  void persistChannel(e.target.value, isFirstBoot);
                }
              }}
            >
              <option value="">Select a channel…</option>
              {channelGroups.map((group) => (
                <optgroup key={group.guildName} label={group.guildName}>
                  {group.channels.map((ch) => (
                    <option key={ch.id} value={ch.id}>
                      #{ch.name.replace(/^#+/, '')}
                    </option>
                  ))}
                </optgroup>
              ))}
            </select>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={channelsLoading}
              onClick={() => setChannelsNonce((n) => n + 1)}
            >
              {channelsLoading ? 'Refreshing…' : 'Refresh'}
            </button>
          </div>
        </>
      ) : channelsLoading && !channelsLoaded ? (
        <div className="channel-resolve-row channel-resolve-loading" role="status">
          Loading Discord servers and channels…
        </div>
      ) : isConfigured && channelsLoaded && !hasChannelId && activeBot?.invite_url ? (
        <div className="channel-invite-callout" role="status">
          <div className="channel-invite-body">
            <p className="channel-invite-title">
              {botName} isn&apos;t in any Discord server yet.
            </p>
            <p className="channel-invite-copy">
              Invite the bot to your server and return here—channels will appear automatically.
            </p>
          </div>
          <div className="channel-invite-actions">
            <a
              href={activeBot.invite_url}
              target="_blank"
              rel="noopener noreferrer"
              className="btn btn-sm btn-ok"
            >
              Invite to Server ↗
            </a>
            <button
              type="button"
              className="btn btn-sm btn-secondary"
              disabled={channelsLoading}
              onClick={() => setChannelsNonce((n) => n + 1)}
            >
              {channelsLoading ? 'Refreshing…' : 'Refresh'}
            </button>
          </div>
        </div>
      ) : null}
      {channelLookup.kind === 'loading' ? (
        <div className="channel-resolve-row channel-resolve-loading" role="status">
          Checking channel…
        </div>
      ) : channelLookup.kind === 'resolved' && isFirstBoot && !hasChannelOptions ? (
        <div className="channel-verify-ok" role="status">
          {STRIP_CHECK_ICON}
          <span>
            #{channelLookup.name}
            {channelLookup.guildName ? ` in ${channelLookup.guildName}` : ''}
          </span>
        </div>
      ) : channelLookup.kind === 'error' ? (
        <div className="channel-invite-callout" role="status">
          <div className="channel-invite-body">
            <p className="channel-invite-title">
              {botName} isn&apos;t in that server or can&apos;t access this channel yet.
            </p>
            <p className="channel-invite-copy">
              {activeBot?.invite_url
                ? 'Open the invite link to add the bot to your server (and grant channel access if it is a private channel), then check again.'
                : 'Add the bot to your server (and grant channel access if it is a private channel), then check again.'}
            </p>
          </div>
          <div className="channel-invite-actions">
            {activeBot?.invite_url ? (
              <a
                href={activeBot.invite_url}
                target="_blank"
                rel="noopener noreferrer"
                className="btn btn-sm btn-ok"
              >
                Invite to Server ↗
              </a>
            ) : null}
            <button
              type="button"
              className="btn btn-sm btn-secondary"
              onClick={() => setLookupNonce((n) => n + 1)}
            >
              Check again
            </button>
          </div>
        </div>
      ) : null}
      <p className="step-help">
        Used for system alerts, test messages, starter routines, and app notifications.
      </p>
      <details className="help-disclosure">
        <summary>Enter channel ID manually</summary>
        <div className="manual-paste-body">{manualChannelInput}</div>
      </details>
    </div>
  );

  return (
    <section className="screen-card" aria-labelledby="step-discord-heading">
      <div className="screen-hero">
        <div
          className={`hero-badge ${isDiscordReady ? 'hero-badge-ok' : 'hero-badge-info'}`}
          aria-hidden="true"
        >
          {isDiscordReady ? CHECK_HERO_ICON : CHAT_HERO_ICON}
        </div>
        <h1 id="step-discord-heading" className="screen-title">
          {heroHeading}
        </h1>
        <p className="screen-subtitle">{heroSubtitle}</p>
      </div>

      <div className="form-surface">
        {isConfigured ? (
          <>
            {activeBot ? (
              <div className="gh-step-row-done">
                <div className="gh-step-row-done-main">
                  {activeBot.avatar_url ? (
                    <img
                      src={activeBot.avatar_url}
                      alt={`${activeBot.username} avatar`}
                      className="bot-avatar-sm"
                      width={28}
                      height={28}
                    />
                  ) : (
                    <span className="gh-step-num done" aria-hidden="true">
                      {STRIP_CHECK_ICON}
                    </span>
                  )}
                  <div className="verified-bot-meta">
                    <span className="gh-step-done-label">
                      {activeBot.global_name || activeBot.username}
                    </span>
                    <span className="verified-bot-handle">@{activeBot.username}</span>
                  </div>
                </div>
              </div>
            ) : (
              <div className="gh-step-row-done">
                <div className="gh-step-row-done-main">
                  <span className="gh-step-num done" aria-hidden="true">
                    {STRIP_CHECK_ICON}
                  </span>
                  <span className="gh-step-done-label">Discord bot token configured</span>
                </div>
                <span className="badge badge-ok">Configured</span>
              </div>
            )}

            {readinessChecklist}

            {isFirstBoot ? (
              resolvedChannel !== null && !channelEditorOpen ? (
                <div className="gh-step-row-done" role="status">
                  <div className="gh-step-row-done-main">
                    <span className="gh-step-num done" aria-hidden="true">
                      {STRIP_CHECK_ICON}
                    </span>
                    <span className="gh-step-done-label">
                      #{resolvedChannel.name}
                      {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                    </span>
                  </div>
                  <button
                    type="button"
                    className="text-link-btn gh-manual-link"
                    onClick={() => setChannelEditorOpen(true)}
                  >
                    Change
                  </button>
                </div>
              ) : (
                <div className="gh-step-card">
                  <div className="gh-step-header">
                    <div className="gh-step-title-group">
                      <span className="gh-step-num" aria-hidden="true">
                        2
                      </span>
                      <h2 className="gh-step-title">Choose your default channel</h2>
                    </div>
                    {resolvedChannel !== null && channelEditorOpen ? (
                      <button
                        type="button"
                        className="text-link-btn gh-manual-link"
                        onClick={() => setChannelEditorOpen(false)}
                      >
                        Done
                      </button>
                    ) : null}
                  </div>
                  {channelField}
                </div>
              )
            ) : (
              <>
                {resolvedChannel !== null ? (
                  <div className="gh-step-row-done" role="status">
                    <div className="gh-step-row-done-main">
                      <span className="gh-step-num done" aria-hidden="true">
                        {STRIP_CHECK_ICON}
                      </span>
                      <div className="verified-bot-meta">
                        <span className="gh-step-done-label">
                          #{resolvedChannel.name}
                          {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                        </span>
                        <span className="verified-bot-handle">{trimmedChannelId}</span>
                      </div>
                    </div>
                    <span className="badge badge-ok">Default channel</span>
                  </div>
                ) : null}

                {resolvedChannel !== null || channelEditorOpen ? (
                  <details
                    className="manual-paste-disclosure"
                    open={channelEditorOpen || resolvedChannel === null}
                    onToggle={(e) => setChannelEditorOpen(e.currentTarget.open)}
                  >
                    <summary>Change default Discord channel</summary>
                    <div className="manual-paste-body">{channelField}</div>
                  </details>
                ) : (
                  <div className="gh-step-card">
                    <div className="gh-step-header">
                      <div className="gh-step-title-group">
                        <span className="gh-step-num" aria-hidden="true">
                          2
                        </span>
                        <h2 className="gh-step-title">Choose your default channel</h2>
                      </div>
                    </div>
                    {channelField}
                  </div>
                )}
              </>
            )}

            {feedback ? (
              <StatusBanner
                variant={feedback.variant}
                message={feedback.message}
                onDismiss={() => setFeedback(null)}
              />
            ) : null}

            <details className="manual-paste-disclosure">
              <summary>Replace Discord bot token</summary>
              {tokenForm}
            </details>
          </>
        ) : (
          <>
            <div className="gh-step-card">
              <div className="gh-step-header">
                <div className="gh-step-title-group">
                  <span className="gh-step-num" aria-hidden="true">
                    1
                  </span>
                  <h2 className="gh-step-title">Connect your Discord bot</h2>
                </div>
              </div>
              {tokenForm}

              <details className="help-disclosure">
                <summary>Need help getting a Discord bot token?</summary>
                <ol className="help-steps">
                  <li>
                    Open the{' '}
                    <a
                      href="https://discord.com/developers/applications"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      Discord Developer Portal
                    </a>{' '}
                    and create a New Application.
                  </li>
                  <li>
                    Go to <strong>Bot</strong>, enable <strong>Message Content Intent</strong>, and
                    click <strong>Reset Token</strong>.
                  </li>
                  <li>
                    Copy the token and paste it above—we&apos;ll verify it automatically and
                    generate your invite link.
                  </li>
                </ol>
              </details>
            </div>

            <div className="gh-step-card gh-step-collapsed">
              <div className="gh-step-header">
                <div className="gh-step-title-group">
                  <span className="gh-step-num gh-step-num-muted" aria-hidden="true">
                    2
                  </span>
                  <h2 className="gh-step-title">Choose your default channel</h2>
                </div>
              </div>
            </div>

            {feedback ? (
              <StatusBanner
                variant={feedback.variant}
                message={feedback.message}
                onDismiss={() => setFeedback(null)}
              />
            ) : null}
          </>
        )}

        <div className="screen-footer">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(1)}>
            ← Back
          </button>
          <button
            type="button"
            className="btn btn-primary"
            disabled={!canContinue}
            title={continueTitle}
            onClick={() => setStep(3)}
          >
            Continue →
          </button>
        </div>
      </div>
    </section>
  );
}
