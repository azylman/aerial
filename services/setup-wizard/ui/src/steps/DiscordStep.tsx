import { Badge, Button, Card, Field } from '@aerial/ui';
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
    className="shrink-0"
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

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';
const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";
const STEP_SECTION_CLASS =
  'flex flex-col gap-2.5 border-t-[0.5px] border-[var(--ae-hairline)] first:border-t-0 first:pt-0';
const STEP_DONE_ROW_CLASS =
  'flex items-center justify-between gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-3.5 py-2.5';
const STEP_DONE_BADGE_CLASS =
  'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums';
const STEP_NUM_CLASS =
  'inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-accent/40 bg-accent/16 text-[0.78rem] font-bold text-accent tabular-nums';
const STEP_INPUT_CLASS =
  'h-auto flex-1 min-w-0 rounded-[10px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink';
const NATIVE_SELECT_CLASS =
  'h-10 flex-1 min-w-0 rounded-[10px] border border-[var(--ae-hairline)] bg-surface-elevated px-3 text-[0.93rem] text-ink transition-[border-color] duration-150 ease-out hover:border-accent/50 focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/45 disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-none';
const LINK_BTN_SM_OK =
  'inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full border border-ok/45 bg-ok/15 px-3.5 text-xs font-semibold text-ok! no-underline! transition-[background-color] duration-150 ease-out hover:bg-ok/25 hover:no-underline! focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none';
const INVITE_CALLOUT_CLASS =
  'mt-2 flex flex-col gap-2.5 rounded-xl border-[0.5px] border-warn/35 bg-[var(--ae-inset-fill)] px-3.5 py-3 shadow-[var(--ae-card-highlight)]';
const READINESS_ITEM_CLASS =
  'flex min-w-0 flex-wrap items-center gap-2 px-3.5 py-2.5 text-[0.84rem] leading-[1.35] text-ink';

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
    <form
      className={isConfigured ? 'mt-3 flex flex-col gap-3' : undefined}
      onSubmit={(e) => void handleVerify(e)}
    >
      <Field.Root className="gap-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Field.Label
            htmlFor="discord-token-input"
            className="text-[0.85rem] font-semibold text-ink"
          >
            Discord Bot Token
          </Field.Label>
          <div className="flex items-center gap-1.5">
            <span className="text-[0.74rem] text-[var(--ae-subtle-ink)]">Saved securely</span>
            {isConfigured ? (
              <Badge tone="ok" size="sm">
                Configured
              </Badge>
            ) : null}
          </div>
        </div>
        <div className="flex items-stretch gap-2">
          <Field.Control
            id="discord-token-input"
            type="password"
            className={STEP_INPUT_CLASS}
            value={tokenInput}
            onChange={(e) => {
              lastAttemptedTokenRef.current = '';
              setTokenInput(e.target.value);
            }}
            onPaste={handleTokenPaste}
            placeholder={isConfigured ? 'Paste a new Discord bot token' : 'Paste your Discord bot token'}
            autoComplete="off"
          />
          <Button
            type="submit"
            variant="secondary"
            className="h-auto rounded-full px-5"
            disabled={verifying}
          >
            {verifying ? 'Verifying…' : 'Verify'}
          </Button>
        </div>
      </Field.Root>
    </form>
  );

  const manualChannelInput = (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <label htmlFor="discord-channel-id" className="text-[0.85rem] font-semibold text-ink">
          Default Discord Channel ID
        </label>
        <span className="text-[0.74rem] text-[var(--ae-subtle-ink)]">Required</span>
      </div>
      <div className="flex items-stretch gap-2">
        <Field.Root className="flex-1 min-w-0 gap-0">
          <Field.Control
            id="discord-channel-id"
            type="text"
            inputMode="numeric"
            required
            className={STEP_INPUT_CLASS}
            value={discordChannelId}
            onChange={(e) => setDiscordChannelId(e.target.value)}
            placeholder="123456789012345678"
            autoComplete="off"
          />
        </Field.Root>
        <Button
          variant="secondary"
          className="h-auto rounded-full px-5"
          disabled={!hasValidChannelId || savingChannel}
          onClick={() => void persistChannel(trimmedChannelId, isFirstBoot)}
        >
          {savingChannel ? 'Saving…' : 'Save'}
        </Button>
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
    <ul
      className="m-0 flex list-none flex-col overflow-hidden rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] p-0 shadow-[var(--ae-card-highlight)]"
      aria-label="Discord setup readiness"
    >
      <li className={READINESS_ITEM_CLASS} data-state="done">
        <span className="inline-flex shrink-0 items-center justify-center text-ok" aria-hidden="true">
          {STRIP_CHECK_ICON}
        </span>
        <span className="font-medium">Bot connected</span>
      </li>
      <li
        className={`${READINESS_ITEM_CLASS} border-t-[0.5px] border-[var(--ae-hairline)]`}
        data-state={isIntentDisabled ? 'warn' : 'done'}
      >
        <span
          className={`inline-flex shrink-0 items-center justify-center ${isIntentDisabled ? 'text-warn' : 'text-ok'}`}
          aria-hidden="true"
        >
          {isIntentDisabled ? CHECKLIST_WARN_ICON : STRIP_CHECK_ICON}
        </span>
        <span className="font-medium">
          {isIntentDisabled ? 'Message Content Intent disabled' : 'Message Content Intent enabled'}
        </span>
        {isIntentDisabled ? (
          <>
            <div className="ml-auto inline-flex flex-wrap items-center gap-2">
              <a
                href={intentPortalUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="whitespace-nowrap text-[0.8rem] font-semibold text-warn! underline!"
              >
                Enable in Developer Portal ↗
              </a>
              <Button
                variant="secondary"
                size="sm"
                className="rounded-full"
                disabled={intentChecking || verifying}
                onClick={() => void recheckIntent()}
              >
                {intentChecking ? 'Checking…' : 'Recheck'}
              </Button>
            </div>
            <p className="mt-0.5 mr-0 mb-0 ml-[23px] basis-full text-[0.78rem] leading-[1.4] text-[var(--ae-subtle-ink)]">
              Toggle Message Content Intent on, click <strong>Save Changes</strong>, then return here.
            </p>
          </>
        ) : null}
      </li>
      <li
        className={`${READINESS_ITEM_CLASS} border-t-[0.5px] border-[var(--ae-hairline)]`}
        data-state={resolvedChannel !== null ? 'done' : 'pending'}
      >
        <span
          className={`inline-flex shrink-0 items-center justify-center ${resolvedChannel !== null ? 'text-ok' : 'text-ink-muted'}`}
          aria-hidden="true"
        >
          {resolvedChannel !== null ? STRIP_CHECK_ICON : CHECKLIST_PENDING_ICON}
        </span>
        <span
          className={`font-medium${resolvedChannel === null ? ' text-ink-muted' : ''}`}
        >
          {resolvedChannel !== null
            ? `Default channel selected (#${resolvedChannel.name})`
            : 'Default channel selected'}
        </span>
      </li>
    </ul>
  );

  const channelField = (
    <div className="flex flex-col gap-1.5">
      {hasChannelOptions ? (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label htmlFor="discord-channel-select" className="text-[0.85rem] font-semibold text-ink">
              Default Discord Channel
            </label>
            <span className="text-[0.74rem] text-[var(--ae-subtle-ink)]">Required</span>
          </div>
          <div className="flex items-stretch gap-2">
            <select
              id="discord-channel-select"
              className={NATIVE_SELECT_CLASS}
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
            <Button
              variant="secondary"
              className="h-auto rounded-full px-5"
              disabled={channelsLoading}
              onClick={() => setChannelsNonce((n) => n + 1)}
            >
              {channelsLoading ? 'Refreshing…' : 'Refresh'}
            </Button>
          </div>
        </>
      ) : channelsLoading && !channelsLoaded ? (
        <div
          className="mt-1.5 flex flex-wrap items-center gap-2 text-[0.82rem] text-[var(--ae-subtle-ink)]"
          role="status"
        >
          Loading Discord servers and channels…
        </div>
      ) : isConfigured && channelsLoaded && !hasChannelId && activeBot?.invite_url ? (
        <div className={INVITE_CALLOUT_CLASS} role="status">
          <div className="flex min-w-0 flex-col gap-1">
            <p className="m-0 text-[0.86rem] leading-[1.35] font-semibold text-ink">
              {botName} isn&apos;t in any Discord server yet.
            </p>
            <p className="m-0 text-[0.82rem] leading-[1.4] text-[var(--ae-subtle-ink)]">
              Invite the bot to your server and return here—channels will appear automatically.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <a
              href={activeBot.invite_url}
              target="_blank"
              rel="noopener noreferrer"
              className={LINK_BTN_SM_OK}
            >
              Invite to Server ↗
            </a>
            <Button
              variant="secondary"
              size="sm"
              className="rounded-full"
              disabled={channelsLoading}
              onClick={() => setChannelsNonce((n) => n + 1)}
            >
              {channelsLoading ? 'Refreshing…' : 'Refresh'}
            </Button>
          </div>
        </div>
      ) : null}
      {channelLookup.kind === 'loading' ? (
        <div
          className="mt-1.5 flex flex-wrap items-center gap-2 text-[0.82rem] text-[var(--ae-subtle-ink)]"
          role="status"
        >
          Checking channel…
        </div>
      ) : channelLookup.kind === 'resolved' && isFirstBoot && !hasChannelOptions ? (
        <div
          className="mt-2 flex items-center gap-2 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-3.5 py-2.5 text-[0.84rem] leading-[1.4] font-semibold text-ok"
          role="status"
        >
          {STRIP_CHECK_ICON}
          <span>
            #{channelLookup.name}
            {channelLookup.guildName ? ` in ${channelLookup.guildName}` : ''}
          </span>
        </div>
      ) : channelLookup.kind === 'error' ? (
        <div className={INVITE_CALLOUT_CLASS} role="status">
          <div className="flex min-w-0 flex-col gap-1">
            <p className="m-0 text-[0.86rem] leading-[1.35] font-semibold text-ink">
              {botName} isn&apos;t in that server or can&apos;t access this channel yet.
            </p>
            <p className="m-0 text-[0.82rem] leading-[1.4] text-[var(--ae-subtle-ink)]">
              {activeBot?.invite_url
                ? 'Open the invite link to add the bot to your server (and grant channel access if it is a private channel), then check again.'
                : 'Add the bot to your server (and grant channel access if it is a private channel), then check again.'}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {activeBot?.invite_url ? (
              <a
                href={activeBot.invite_url}
                target="_blank"
                rel="noopener noreferrer"
                className={LINK_BTN_SM_OK}
              >
                Invite to Server ↗
              </a>
            ) : null}
            <Button
              variant="secondary"
              size="sm"
              className="rounded-full"
              onClick={() => setLookupNonce((n) => n + 1)}
            >
              Check again
            </Button>
          </div>
        </div>
      ) : null}
      <p className="m-0 text-[0.82rem] text-[var(--ae-subtle-ink)]">
        Used for system alerts, test messages, starter routines, and app notifications.
      </p>
      <details className="rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none">
        <summary>Enter channel ID manually</summary>
        <div className="mt-3 flex flex-col gap-3">{manualChannelInput}</div>
      </details>
    </div>
  );

  return (
    <section aria-labelledby="step-discord-heading">
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          <div
            className={`mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] ${
              isDiscordReady ? 'bg-ok/14 text-ok' : 'bg-info/14 text-info'
            }`}
            aria-hidden="true"
          >
            {isDiscordReady ? CHECK_HERO_ICON : CHAT_HERO_ICON}
          </div>
          <h1 id="step-discord-heading" className={HERO_TITLE_CLASS}>
            {heroHeading}
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            {heroSubtitle}
          </p>
        </div>

        <div className="flex flex-col gap-3.5">
          {isConfigured ? (
            <>
              {activeBot ? (
                <div className={STEP_DONE_ROW_CLASS}>
                  <div className="flex min-w-0 items-center gap-2.5">
                    {activeBot.avatar_url ? (
                      <img
                        src={activeBot.avatar_url}
                        alt={`${activeBot.username} avatar`}
                        className="size-7 shrink-0 rounded-full border border-ok/45 bg-surface object-cover"
                        width={28}
                        height={28}
                      />
                    ) : (
                      <span className={STEP_DONE_BADGE_CLASS} aria-hidden="true">
                        {STRIP_CHECK_ICON}
                      </span>
                    )}
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <span className="text-[0.88rem] font-semibold text-ok">
                        {activeBot.global_name || activeBot.username}
                      </span>
                      <span className="font-mono text-[0.8rem] font-medium text-[var(--ae-subtle-ink)]">
                        @{activeBot.username}
                      </span>
                    </div>
                  </div>
                </div>
              ) : (
                <div className={STEP_DONE_ROW_CLASS}>
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className={STEP_DONE_BADGE_CLASS} aria-hidden="true">
                      {STRIP_CHECK_ICON}
                    </span>
                    <span className="text-[0.88rem] font-semibold text-ok">
                      Discord bot token configured
                    </span>
                  </div>
                  <Badge tone="ok" size="sm">
                    Configured
                  </Badge>
                </div>
              )}

              {readinessChecklist}

              {isFirstBoot ? (
                resolvedChannel !== null && !channelEditorOpen ? (
                  <div className={STEP_DONE_ROW_CLASS} role="status">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <span className={STEP_DONE_BADGE_CLASS} aria-hidden="true">
                        {STRIP_CHECK_ICON}
                      </span>
                      <span className="text-[0.88rem] font-semibold text-ok">
                        #{resolvedChannel.name}
                        {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                      </span>
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="rounded-full text-[0.78rem] text-[var(--ae-subtle-ink)]"
                      onClick={() => setChannelEditorOpen(true)}
                    >
                      Change
                    </Button>
                  </div>
                ) : (
                  <div className={`${STEP_SECTION_CLASS} py-4`}>
                    <div className="flex flex-wrap items-center justify-between gap-2.5">
                      <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                        <span className={STEP_NUM_CLASS} aria-hidden="true">
                          2
                        </span>
                        <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                          Choose your default channel
                        </h2>
                      </div>
                      {resolvedChannel !== null && channelEditorOpen ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          className="rounded-full text-[0.78rem] text-[var(--ae-subtle-ink)]"
                          onClick={() => setChannelEditorOpen(false)}
                        >
                          Done
                        </Button>
                      ) : null}
                    </div>
                    {channelField}
                  </div>
                )
              ) : (
                <>
                  {resolvedChannel !== null ? (
                    <div className={STEP_DONE_ROW_CLASS} role="status">
                      <div className="flex min-w-0 items-center gap-2.5">
                        <span className={STEP_DONE_BADGE_CLASS} aria-hidden="true">
                          {STRIP_CHECK_ICON}
                        </span>
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <span className="text-[0.88rem] font-semibold text-ok">
                            #{resolvedChannel.name}
                            {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                          </span>
                          <span className="font-mono text-[0.8rem] font-medium text-[var(--ae-subtle-ink)]">
                            {trimmedChannelId}
                          </span>
                        </div>
                      </div>
                      <Badge tone="ok" size="sm">
                        Default channel
                      </Badge>
                    </div>
                  ) : null}

                  {resolvedChannel !== null || channelEditorOpen ? (
                    <details
                      className="rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none"
                      open={channelEditorOpen || resolvedChannel === null}
                      onToggle={(e) => setChannelEditorOpen(e.currentTarget.open)}
                    >
                      <summary>Change default Discord channel</summary>
                      <div className="mt-3 flex flex-col gap-3">{channelField}</div>
                    </details>
                  ) : (
                    <div className={`${STEP_SECTION_CLASS} py-4`}>
                      <div className="flex flex-wrap items-center justify-between gap-2.5">
                        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                          <span className={STEP_NUM_CLASS} aria-hidden="true">
                            2
                          </span>
                          <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                            Choose your default channel
                          </h2>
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

              <details className="rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none">
                <summary>Replace Discord bot token</summary>
                {tokenForm}
              </details>
            </>
          ) : (
            <>
              <div className={`${STEP_SECTION_CLASS} py-4`}>
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                    <span className={STEP_NUM_CLASS} aria-hidden="true">
                      1
                    </span>
                    <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                      Connect your Discord bot
                    </h2>
                  </div>
                </div>
                {tokenForm}

                <details className="rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none">
                  <summary>Need help getting a Discord bot token?</summary>
                  <ol className="mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5 text-[0.85rem] text-[var(--ae-subtle-ink)]">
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

              <div className={`${STEP_SECTION_CLASS} px-4 py-3 opacity-72`}>
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                    <span
                      className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-border bg-surface text-[0.78rem] font-bold text-ink-muted tabular-nums"
                      aria-hidden="true"
                    >
                      2
                    </span>
                    <h2 className="m-0 text-[0.94rem] font-semibold tracking-[-0.015em] text-ink">
                      Choose your default channel
                    </h2>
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

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button variant="ghost" className="rounded-full" onClick={() => setStep(1)}>
              ← Back
            </Button>
            <Button
              variant="primary"
              className="rounded-full"
              disabled={!canContinue}
              title={continueTitle}
              onClick={() => setStep(3)}
            >
              Continue →
            </Button>
          </div>
        </div>
      </Card>
    </section>
  );
}
