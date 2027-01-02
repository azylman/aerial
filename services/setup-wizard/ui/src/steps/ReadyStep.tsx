import { Badge, Banner, Button, Card, CopyButton, Heading, Icon, IconBadge, Link, Text } from '@aerial/ui';
import { useCallback, useEffect, useRef, useState } from 'react';
import { StatusBanner } from '../components/StatusBanner';
import {
  resolveActiveWebhookProvider,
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

const CARD_SHELL_CLASS = 'w-full text-center';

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

const READY_HERO_ICON = <Icon name="check" />;

const ITEM_CHECK_ICON = <Icon name="check" />;

const ITEM_OPTIONAL_ICON = <Icon name="circle" />;

const ITEM_ERROR_ICON = <Icon name="x-circle" />;

const TIP_INFO_ICON = <Icon name="info" />;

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
  const webhookProvider = useWizardStore((s) => s.webhookProvider);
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

  const isClusterReady = Boolean(status?.cluster?.all_ready);
  const isServicesStarting = !isClusterReady;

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
        setRoutinesState({ kind: 'error', message: routineErrors.join(', ') });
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

  const activeWebhookProvider = resolveActiveWebhookProvider(status, webhookProvider);
  const isFunnelActive = activeWebhookProvider !== null;
  const publicWebhookLabel =
    activeWebhookProvider === 'cloudflared' ? 'Cloudflare Tunnel' : 'Tailscale Funnel';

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
  const combinedError = errorParts.join(', ');
  const hasActivationError = introState.kind === 'error' || routinesState.kind === 'error';
  const summaryBadgeTone = isServicesStarting
    ? 'info'
    : hasActivationError
      ? 'warn'
      : 'ok';
  const summaryBadgeLabel = isServicesStarting
    ? 'Services starting'
    : hasActivationError
      ? 'Needs attention'
      : 'All systems ready';

  const discordStatusCopy =
    introState.kind === 'sent'
      ? `${channelLabel || 'Connected'} — intro sent`
      : introState.kind === 'error'
        ? `${channelLabel || 'Connected'} — intro failed`
        : isServicesStarting
          ? `${channelLabel || 'Connected'} — waiting for services…`
          : targetChannel
            ? `${channelLabel || 'Connected'} — sending intro…`
            : 'Connected';

  const routinesStatusCopy =
    routinesState.kind === 'active'
      ? 'Health alerts, briefs & proactive routines'
      : routinesState.kind === 'error'
        ? 'Activation failed'
        : isServicesStarting
          ? 'Waiting for services…'
          : 'Activating…';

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
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          <IconBadge size="md" tone="ok" className="mx-auto mb-4 flex" aria-hidden="true">
            {READY_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-ready-heading" className="mb-3">
            {assistantName} is live!
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            {subtitleCopy}
          </Text>
        </div>

        <div className="flex w-full flex-col items-center gap-2" role="group" aria-label="Try saying">
          <Text as="span" size="xs" weight="semibold" tone="muted">
            Try saying in Discord
          </Text>
          <div className="flex w-full flex-wrap justify-center gap-2">
            {starterPrompts.map((prompt) => (
              <CopyButton
                key={prompt}
                value={prompt}
                label={prompt}
                copiedLabel="Copied!"
                touchTarget
              />
            ))}
          </div>
        </div>

        <div className="flex w-full flex-col items-center gap-2">
          <div className="flex w-full flex-col flex-wrap items-center justify-center gap-3 sm:flex-row">
            {discordAppHref ? (
              <Button
                variant="primary"
                touchTarget
                nativeButton={false}
                role="link"
                className="w-full sm:w-auto"
                render={<a href={discordAppHref} />}
              >
                Open in Discord
              </Button>
            ) : (
              <Button
                variant="primary"
                touchTarget
                nativeButton={false}
                role="link"
                className="w-full sm:w-auto"
                render={
                  <a
                    href={discordWebHref}
                    target="_blank"
                    rel="noopener noreferrer"
                  />
                }
              >
                Open Discord
              </Button>
            )}
            <Button
              variant="secondary"
              touchTarget
              nativeButton={false}
              role="link"
              className="w-full sm:w-auto"
              render={<a href={resolveConsoleHref(window.location, status?.gateway_port)} />}
            >
              Open Console
            </Button>
          </div>
          {discordAppHref ? (
            <Text as="span" size="sm" weight="medium">
              <Link href={discordWebHref} variant="subtle" external>
                Open in browser
              </Link>
            </Text>
          ) : null}
        </div>

        {combinedError ? (
          <div className="flex w-full flex-col items-center gap-2.5 text-left">
            <StatusBanner variant="error" message={combinedError} />
            <Button
              variant="secondary"
              size="sm"
              touchTarget
              onClick={handleRetry}
              disabled={introState.kind === 'pending' || routinesState.kind === 'pending'}
            >
              Retry
            </Button>
          </div>
        ) : null}

        <div className="flex w-full min-w-0 flex-col gap-3.5 border-y border-border py-4 text-left">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <Text as="span" weight="semibold">
              What&apos;s Active
            </Text>
            <Badge
              tone={summaryBadgeTone}
              dot={summaryBadgeTone === 'ok'}
            >
              {summaryBadgeLabel}
            </Badge>
          </div>

          <ul
            aria-label="Active services summary"
            className="m-0 grid list-none grid-cols-1 gap-x-4 gap-y-3 p-0 sm:grid-cols-2"
          >
            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge
                size="sm"
                tone={introState.kind === 'error' ? 'danger' : 'ok'}
                data-state={introState.kind === 'error' ? 'error' : 'ok'}
                aria-hidden="true"
              >
                {introState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">Discord Bot</Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  {discordStatusCopy}
                </Text>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge size="sm" tone="ok" aria-hidden="true">
                {ITEM_CHECK_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">AI Engine</Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  {activeEngineName}
                </Text>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge size="sm" tone="ok" aria-hidden="true">
                {ITEM_CHECK_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">
                  Settings Repository
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  Synced with GitHub
                </Text>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge
                size="sm"
                tone={connectedApps.length > 0 ? 'ok' : 'neutral'}
                aria-hidden="true"
              >
                {connectedApps.length > 0 ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">
                  Connected Apps
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  {connectedApps.length > 0 ? connectedApps.join(', ') : 'Optional — add anytime'}
                </Text>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge
                size="sm"
                tone={isFunnelActive ? 'ok' : 'neutral'}
                aria-hidden="true"
              >
                {isFunnelActive ? ITEM_CHECK_ICON : ITEM_OPTIONAL_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">
                  {publicWebhookLabel}
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  {isFunnelActive ? 'HTTPS webhooks active' : 'Optional — not configured'}
                </Text>
              </div>
            </li>

            <li className="flex min-w-0 items-start gap-2.5">
              <IconBadge
                size="sm"
                tone={routinesState.kind === 'error' ? 'danger' : 'ok'}
                data-state={routinesState.kind === 'error' ? 'error' : 'ok'}
                aria-hidden="true"
              >
                {routinesState.kind === 'error' ? ITEM_ERROR_ICON : ITEM_CHECK_ICON}
              </IconBadge>
              <div className="flex min-w-0 flex-col gap-0.5">
                <Text as="span" weight="semibold" className="break-words">
                  Starter Routines
                </Text>
                <Text as="span" size="xs" tone="muted" className="break-words">
                  {routinesStatusCopy}
                </Text>
              </div>
            </li>
          </ul>
        </div>

        <Banner tone="accent" role="note" icon={TIP_INFO_ICON} className="text-left">
          You can customize {assistantName}&apos;s personality and routines anytime—just ask directly in Discord.
        </Banner>

        <div className="flex flex-wrap items-center justify-center gap-x-2.5 gap-y-2">
          <Button
            variant="ghost"
            size="sm"
            touchTarget
            onClick={() => void handleResendIntro()}
            disabled={!targetChannel || introState.kind === 'pending'}
          >
            Resend intro
          </Button>
          <Button variant="ghost" size="sm" touchTarget onClick={() => setStep(6)}>
            Connect more apps
          </Button>
          <Button variant="ghost" size="sm" touchTarget onClick={() => setStep(1)}>
            Re-run setup
          </Button>
        </div>
      </Card>
    </section>
  );
}
