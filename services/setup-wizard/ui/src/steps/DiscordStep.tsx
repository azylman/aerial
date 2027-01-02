import {
  Badge,
  Banner,
  Button,
  Card,
  Combobox,
  Field,
  Heading,
  Icon,
  IconBadge,
  Link,
  PasswordField,
  Text,
  Tooltip,
} from '@aerial/ui';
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
import { Disclosure } from '../components/Disclosure';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore, type BannerState } from '../store/wizardStore';

const DISCORD_SNOWFLAKE_RE = /^\d{17,20}$/;
const DISCORD_BOT_TOKEN_RE = /^[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{20,}$/;

type ChannelLookupState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'resolved'; name: string; guildName?: string }
  | { kind: 'error' };

const CHAT_HERO_ICON = <Icon name="chat" size={18} />;

const CHECK_HERO_ICON = <Icon name="check" size={18} />;

const STRIP_CHECK_ICON = <Icon name="check" size={15} />;

const CHECKLIST_WARN_ICON = <Icon name="warning" size={15} />;

const CHECKLIST_PENDING_ICON = <Icon name="circle" size={15} />;

const CARD_SHELL_CLASS = 'w-full';
const STEP_SECTION_CLASS =
  'flex flex-col gap-2.5 border-t border-border first:border-t-0 first:pt-0';
const STEP_INPUT_CLASS = 'flex-1 min-w-0';
const SECRET_GROUP_CLASS = 'flex-1 min-w-0';
const READINESS_ITEM_CLASS = 'flex min-w-0 flex-wrap items-center gap-2 px-3.5 py-2.5';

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
  const [failedAvatarUrl, setFailedAvatarUrl] = useState<string | null>(null);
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
    const groups: { value: string; items: DiscordChannelInfo[] }[] = [];
    const byGuild = new Map<string, DiscordChannelInfo[]>();
    for (const ch of availableChannels) {
      const g = ch.guild_name?.trim() || 'Server';
      let list = byGuild.get(g);
      if (!list) {
        list = [];
        byGuild.set(g, list);
        groups.push({ value: g, items: list });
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
          <Field.Label htmlFor="discord-token-input">
            Discord Bot Token
          </Field.Label>
          <div className="flex items-center gap-1.5">
            <Text as="span" size="xs" tone="muted">Saved securely</Text>
            {isConfigured ? (
              <Badge tone="ok">
                Configured
              </Badge>
            ) : null}
          </div>
        </div>
        <div className="flex flex-wrap items-stretch gap-2 sm:flex-nowrap">
          <PasswordField.Root>
            <PasswordField.Group className={SECRET_GROUP_CLASS}>
              <PasswordField.Input
                id="discord-token-input"
                value={tokenInput}
                onChange={(e) => {
                  lastAttemptedTokenRef.current = '';
                  setTokenInput(e.target.value);
                }}
                onPaste={handleTokenPaste}
                placeholder={isConfigured ? 'Paste a new Discord bot token' : 'Paste your Discord bot token'}
                autoComplete="off"
              />
              <PasswordField.Toggle />
            </PasswordField.Group>
          </PasswordField.Root>
          <Button
            type="submit"
            variant="secondary"
            disabled={verifying}
          >
            {verifying ? 'Verifying…' : 'Verify'}
          </Button>
        </div>
      </Field.Root>
    </form>
  );

  const manualChannelInput = (
    <Field.Root className="gap-1.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Field.Label htmlFor="discord-channel-id">
          Default Discord Channel ID
        </Field.Label>
        <Text as="span" size="xs" tone="muted">Required</Text>
      </div>
      <div className="flex flex-wrap items-stretch gap-2 sm:flex-nowrap">
        <Field.Control
          id="discord-channel-id"
          type="text"
          inputMode="numeric"
          required
          aria-invalid={hasChannelId && !hasValidChannelId}
          aria-describedby={hasChannelId && !hasValidChannelId ? 'discord-channel-id-error' : undefined}
          className={STEP_INPUT_CLASS}
          value={discordChannelId}
          onChange={(e) => setDiscordChannelId(e.target.value)}
          placeholder="123456789012345678"
          autoComplete="off"
        />
        <Button
          variant="secondary"
          disabled={!hasValidChannelId || savingChannel}
          onClick={() => void persistChannel(trimmedChannelId, isFirstBoot)}
        >
          {savingChannel ? 'Saving…' : 'Save'}
        </Button>
      </div>
      {hasChannelId && !hasValidChannelId ? (
        <Text as="span" id="discord-channel-id-error" size="xs" weight="medium" tone="danger" role="alert">
          Enter a valid 17–20 digit Discord Channel ID.
        </Text>
      ) : null}
    </Field.Root>
  );

  const hasChannelOptions = isConfigured && availableChannels.length > 0;
  const selectedChannelOption =
    availableChannels.find((ch) => ch.id === trimmedChannelId) ?? null;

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
    <Card variant="recessed" padding="none">
      <ul
        className="m-0 flex list-none flex-col p-0"
        aria-label="Discord setup readiness"
      >
      <li className={READINESS_ITEM_CLASS} data-state="done">
        <Text as="span" tone="ok" className="inline-flex shrink-0 items-center justify-center" aria-hidden="true">
          {STRIP_CHECK_ICON}
        </Text>
        <Text as="span" weight="medium">Bot connected</Text>
      </li>
      <li
        className={`${READINESS_ITEM_CLASS} border-t border-border`}
        data-state={isIntentDisabled ? 'warn' : 'done'}
      >
        <Text
          as="span"
          tone={isIntentDisabled ? 'warn' : 'ok'}
          className="inline-flex shrink-0 items-center justify-center"
          aria-hidden="true"
        >
          {isIntentDisabled ? CHECKLIST_WARN_ICON : STRIP_CHECK_ICON}
        </Text>
        <Text as="span" weight="medium">
          {isIntentDisabled ? 'Message Content Intent disabled' : 'Message Content Intent enabled'}
        </Text>
        {isIntentDisabled ? (
          <>
            <div className="ml-auto inline-flex flex-wrap items-center gap-2">
              <Link href={intentPortalUrl} external className="inline-flex items-center gap-1 whitespace-nowrap">
                Enable in Developer Portal
                <Icon name="arrow-up-right" size={14} />
              </Link>
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                disabled={intentChecking || verifying}
                onClick={() => void recheckIntent()}
              >
                {intentChecking ? 'Checking…' : 'Recheck'}
              </Button>
            </div>
            <Text size="xs" tone="muted" className="mt-0.5 ml-6 basis-full">
              Toggle Message Content Intent on, click{' '}
              <Text as="strong" size="xs" weight="semibold" tone="muted">
                Save Changes
              </Text>
              , then return here.
            </Text>
          </>
        ) : null}
      </li>
      <li
        className={`${READINESS_ITEM_CLASS} border-t border-border`}
        data-state={resolvedChannel !== null ? 'done' : 'pending'}
      >
        <Text
          as="span"
          tone={resolvedChannel !== null ? 'ok' : 'muted'}
          className="inline-flex shrink-0 items-center justify-center"
          aria-hidden="true"
        >
          {resolvedChannel !== null ? STRIP_CHECK_ICON : CHECKLIST_PENDING_ICON}
        </Text>
        <Text as="span" weight="medium" tone={resolvedChannel === null ? 'muted' : 'default'}>
          {resolvedChannel !== null
            ? `Default channel selected (#${resolvedChannel.name})`
            : 'Default channel selected'}
        </Text>
      </li>
      </ul>
    </Card>
  );

  const channelField = (
    <div className="flex flex-col gap-1.5">
      {hasChannelOptions ? (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Field.Root className="gap-0">
              <Field.Label htmlFor="discord-channel-select">
                Default Discord Channel
              </Field.Label>
            </Field.Root>
            <Text as="span" size="xs" tone="muted">Required</Text>
          </div>
          <div className="flex flex-wrap items-stretch gap-2 sm:flex-nowrap">
            <Combobox.Root
              items={channelGroups}
              value={selectedChannelOption}
              isItemEqualToValue={(a, b) => a.id === b.id}
              itemToStringLabel={(ch) => `#${ch.name.replace(/^#+/, '')}`}
              itemToStringValue={(ch) => ch.id}
              onValueChange={(picked) => {
                if (picked) {
                  setDiscordChannel(picked);
                  void persistChannel(picked.id, isFirstBoot);
                }
              }}
            >
              <div className="relative flex min-w-0 flex-1 items-center">
                <Combobox.Input
                  id="discord-channel-select"
                  placeholder="Select a channel…"
                />
                <div className="absolute right-0.5">
                  <Combobox.Trigger
                    aria-label="Toggle channel list"
                    render={<Button iconOnly variant="ghost" size="sm" touchTarget aria-label="Toggle channel list" />}
                  >
                    <Icon name="chevron-down" size={16} />
                  </Combobox.Trigger>
                </div>
              </div>
              <Combobox.Portal>
                <Combobox.Positioner>
                  <Combobox.Popup>
                    <Combobox.Empty>No matching channels</Combobox.Empty>
                    <Combobox.List>
                      {(group: { value: string; items: DiscordChannelInfo[] }) => (
                        <Combobox.Group key={group.value} items={group.items}>
                          <Combobox.GroupLabel>{group.value}</Combobox.GroupLabel>
                          <Combobox.Collection>
                            {(ch: DiscordChannelInfo) => (
                              <Combobox.Item key={ch.id} value={ch}>
                                #{ch.name.replace(/^#+/, '')}
                              </Combobox.Item>
                            )}
                          </Combobox.Collection>
                        </Combobox.Group>
                      )}
                    </Combobox.List>
                  </Combobox.Popup>
                </Combobox.Positioner>
              </Combobox.Portal>
            </Combobox.Root>
            <Button
              variant="secondary"
              disabled={channelsLoading}
              onClick={() => setChannelsNonce((n) => n + 1)}
            >
              {channelsLoading ? 'Refreshing…' : 'Refresh'}
            </Button>
          </div>
        </>
      ) : channelsLoading && !channelsLoaded ? (
        <div
          className="mt-1.5 flex flex-wrap items-center gap-2"
          role="status"
          aria-live="polite"
        >
          <Text tone="muted">Loading Discord servers and channels…</Text>
        </div>
      ) : isConfigured && channelsLoaded && !hasChannelId && activeBot?.invite_url ? (
        <Banner
          tone="warn"
          role="status"
          title={`${botName} isn't in any Discord server yet.`}
          className="mt-2"
        >
          <div className="flex min-w-0 flex-col gap-2.5">
            <Text tone="muted">
              Invite the bot to your server and return here—channels will appear automatically.
            </Text>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                nativeButton={false}
                role="link"
                render={
                  <a
                    href={activeBot.invite_url}
                    target="_blank"
                    rel="noopener noreferrer"
                  />
                }
              >
                Invite to Server
                <Icon name="arrow-up-right" size={14} />
              </Button>
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                disabled={channelsLoading}
                onClick={() => setChannelsNonce((n) => n + 1)}
              >
                {channelsLoading ? 'Refreshing…' : 'Refresh'}
              </Button>
            </div>
          </div>
        </Banner>
      ) : null}
      {channelLookup.kind === 'loading' ? (
        <div
          className="mt-1.5 flex flex-wrap items-center gap-2"
          role="status"
          aria-live="polite"
        >
          <Text tone="muted">Checking channel…</Text>
        </div>
      ) : channelLookup.kind === 'resolved' && isFirstBoot && !hasChannelOptions ? (
        <Banner tone="ok" role="status" icon={STRIP_CHECK_ICON} className="mt-2">
          <Text as="span" weight="semibold" tone="ok">
            #{channelLookup.name}
            {channelLookup.guildName ? ` in ${channelLookup.guildName}` : ''}
          </Text>
        </Banner>
      ) : channelLookup.kind === 'error' ? (
        <Banner
          tone="warn"
          role="status"
          title={`${botName} isn't in that server or can't access this channel yet.`}
          className="mt-2"
        >
          <div className="flex min-w-0 flex-col gap-2.5">
            <Text tone="muted">
              {activeBot?.invite_url
                ? 'Open the invite link to add the bot to your server (and grant channel access if it is a private channel), then check again.'
                : 'Add the bot to your server (and grant channel access if it is a private channel), then check again.'}
            </Text>
            <div className="flex flex-wrap items-center gap-2">
              {activeBot?.invite_url ? (
                <Button
                  variant="secondary"
                  size="sm"
                  touchTarget
                  nativeButton={false}
                  role="link"
                  render={
                    <a
                      href={activeBot.invite_url}
                      target="_blank"
                      rel="noopener noreferrer"
                    />
                  }
                >
                  Invite to Server
                  <Icon name="arrow-up-right" size={14} />
                </Button>
              ) : null}
              <Button
                variant="secondary"
                size="sm"
                touchTarget
                onClick={() => setLookupNonce((n) => n + 1)}
              >
                Check again
              </Button>
            </div>
          </div>
        </Banner>
      ) : null}
      <Text tone="muted">
        Used for system alerts, test messages, starter routines, and app notifications.
      </Text>
      <Disclosure summary="Enter channel ID manually">
        <div className="mt-3 flex flex-col gap-3">{manualChannelInput}</div>
      </Disclosure>
    </div>
  );

  return (
    <section aria-labelledby="step-discord-heading">
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          <IconBadge
            size="md"
            tone={isDiscordReady ? 'ok' : 'info'}
            className="mx-auto mb-4 flex"
            aria-hidden="true"
          >
            {isDiscordReady ? CHECK_HERO_ICON : CHAT_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-discord-heading" className="mb-3">
            {heroHeading}
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            {heroSubtitle}
          </Text>
        </div>

        <div className="flex flex-col gap-3.5">
          {isConfigured ? (
            <>
              {activeBot ? (
                <Banner tone="ok" role="status" icon={null}>
                  <div className="flex min-w-0 items-center gap-2.5">
                    {activeBot.avatar_url && failedAvatarUrl !== activeBot.avatar_url ? (
                      <img
                        src={activeBot.avatar_url}
                        alt={`${activeBot.username} avatar`}
                        className="size-8 shrink-0 rounded-full border border-border object-cover"
                        onError={() => setFailedAvatarUrl(activeBot.avatar_url ?? null)}
                      />
                    ) : (
                      <IconBadge size="sm" tone="ok" aria-hidden="true">
                        {STRIP_CHECK_ICON}
                      </IconBadge>
                    )}
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <Text as="span" weight="semibold" tone="ok" className="min-w-0 break-words">
                        {activeBot.global_name || activeBot.username}
                      </Text>
                      <Text as="span" weight="medium" tone="muted" mono className="min-w-0 break-all">
                        @{activeBot.username}
                      </Text>
                    </div>
                  </div>
                </Banner>
              ) : (
                <Banner
                  tone="ok"
                  role="status"
                  icon={STRIP_CHECK_ICON}
                  action={
                    <Badge tone="ok">
                      Configured
                    </Badge>
                  }
                >
                  <Text as="span" weight="semibold" tone="ok">
                    Discord bot token configured
                  </Text>
                </Banner>
              )}

              {readinessChecklist}

              {isFirstBoot ? (
                resolvedChannel !== null && !channelEditorOpen ? (
                  <Banner
                    tone="ok"
                    role="status"
                    icon={STRIP_CHECK_ICON}
                    action={
                      <Button
                        variant="ghost"
                        size="sm"
                        touchTarget
                        onClick={() => setChannelEditorOpen(true)}
                      >
                        Change
                      </Button>
                    }
                  >
                    <Text as="span" weight="semibold" tone="ok" className="min-w-0 break-words">
                      #{resolvedChannel.name}
                      {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                    </Text>
                  </Banner>
                ) : (
                  <div className={`${STEP_SECTION_CLASS} py-4`}>
                    <div className="flex flex-wrap items-center justify-between gap-2.5">
                      <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                        <IconBadge size="sm" tone="accent" aria-hidden="true">
                          <Text as="span" size="xs" weight="bold" tone="accent" tabular>2</Text>
                        </IconBadge>
                        <Heading level={2} size="md">
                          Choose your default channel
                        </Heading>
                      </div>
                      {resolvedChannel !== null && channelEditorOpen ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          touchTarget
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
                    <Banner
                      tone="ok"
                      role="status"
                      icon={STRIP_CHECK_ICON}
                      action={
                        <Badge tone="ok">
                          Default channel
                        </Badge>
                      }
                    >
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <Text as="span" weight="semibold" tone="ok" className="min-w-0 break-words">
                          #{resolvedChannel.name}
                          {resolvedChannel.guildName ? ` in ${resolvedChannel.guildName}` : ''}
                        </Text>
                        <Text as="span" weight="medium" tone="muted" mono className="min-w-0 break-all">
                          {trimmedChannelId}
                        </Text>
                      </div>
                    </Banner>
                  ) : null}

                  {resolvedChannel !== null || channelEditorOpen ? (
                    <Disclosure
                      summary="Change default Discord channel"
                      open={channelEditorOpen || resolvedChannel === null}
                      onOpenChange={setChannelEditorOpen}
                    >
                      <div className="mt-3 flex flex-col gap-3">{channelField}</div>
                    </Disclosure>
                  ) : (
                    <div className={`${STEP_SECTION_CLASS} py-4`}>
                      <div className="flex flex-wrap items-center justify-between gap-2.5">
                        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                          <IconBadge size="sm" tone="accent" aria-hidden="true">
                            <Text as="span" size="xs" weight="bold" tone="accent" tabular>2</Text>
                          </IconBadge>
                          <Heading level={2} size="md">
                            Choose your default channel
                          </Heading>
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

              <Disclosure summary="Replace Discord bot token">
                {tokenForm}
              </Disclosure>
            </>
          ) : (
            <>
              <div className={`${STEP_SECTION_CLASS} py-4`}>
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                    <IconBadge size="sm" tone="accent" aria-hidden="true">
                      <Text as="span" size="xs" weight="bold" tone="accent" tabular>1</Text>
                    </IconBadge>
                    <Heading level={2} size="md">
                      Connect your Discord bot
                    </Heading>
                  </div>
                </div>
                {tokenForm}

                <Disclosure summary="Need help getting a Discord bot token?">
                  <ol className="mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5">
                    <li>
                      Open the{' '}
                      <Link href="https://discord.com/developers/applications" external>
                        Discord Developer Portal
                      </Link>{' '}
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
                </Disclosure>
              </div>

              <div className={`${STEP_SECTION_CLASS} px-4 py-3`}>
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-2.5">
                    <IconBadge size="sm" tone="neutral" aria-hidden="true">
                      <Text as="span" size="xs" weight="bold" tone="muted" tabular>2</Text>
                    </IconBadge>
                    <Heading level={2} size="md" tone="muted">
                      Choose your default channel
                    </Heading>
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
            <Button variant="ghost" onClick={() => setStep(1)}>
              <Icon name="arrow-left" size={14} />
              Back
            </Button>
            <Tooltip.Root disabled={!continueTitle}>
              <Tooltip.Trigger
                render={
                  <Button
                    variant="primary"
                    disabled={!canContinue}
                    focusableWhenDisabled
                    onClick={() => setStep(3)}
                  />
                }
              >
                Continue
                <Icon name="arrow-right" size={14} />
              </Tooltip.Trigger>
              {continueTitle ? (
                <Tooltip.Portal>
                  <Tooltip.Positioner>
                    <Tooltip.Popup>{continueTitle}</Tooltip.Popup>
                  </Tooltip.Positioner>
                </Tooltip.Portal>
              ) : null}
            </Tooltip.Root>
          </div>
        </div>
      </Card>
    </section>
  );
}
