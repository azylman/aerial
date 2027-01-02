import {
  Banner,
  Button,
  Card,
  Field,
  Heading,
  Icon,
  IconBadge,
  InlineCode,
  Link,
  PasswordField,
  StatusDot,
  Text,
  Toggle,
  ToggleGroup,
} from '@aerial/ui';
import { useEffect, useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import type { ConfigureAddonRequest, ConfigureAddonResponse } from '../api/schemas';
import { Disclosure } from '../components/Disclosure';
import { StatusBanner } from '../components/StatusBanner';
import { WebhookSyncStatus } from '../components/WebhookSyncStatus';
import { useWebhookSync } from '../hooks/useWebhookSync';
import {
  resolveActiveWebhookProvider,
  safeLocalStorageGet,
  safeLocalStorageRemove,
  safeLocalStorageSet,
  useWizardStore,
  type WebhookProvider,
} from '../store/wizardStore';

type SubmitState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; response: ConfigureAddonResponse; message: string }
  | { kind: 'error'; message: string };

type KeyValidation =
  | { kind: 'empty' }
  | { kind: 'valid' }
  | { kind: 'invalid'; message: string };

const TAILSCALE_AUTH_KEY_RE = /^tskey-auth-[A-Za-z0-9_-]{6,}-[A-Za-z0-9_-]{8,}$/;
const CLOUDFLARED_FQDN_RE =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$/;
const MAX_FQDN_LENGTH = 253;

const CARD_SHELL_CLASS = 'w-full';

const COMPARE_LIST_CLASS = 'm-0 flex list-disc flex-col gap-1.5 pl-5';

export function validateTailscaleAuthKey(raw: string): KeyValidation {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { kind: 'empty' };
  }
  if (trimmed.startsWith('tskey-api-')) {
    return {
      kind: 'invalid',
      message: 'That looks like a Tailscale API key (tskey-api-). Generate an auth key (tskey-auth-) instead.',
    };
  }
  if (trimmed.startsWith('tskey-client-')) {
    return {
      kind: 'invalid',
      message: 'That looks like an OAuth client secret (tskey-client-). Generate an auth key (tskey-auth-) instead.',
    };
  }
  if (!TAILSCALE_AUTH_KEY_RE.test(trimmed)) {
    return {
      kind: 'invalid',
      message: 'Auth keys start with tskey-auth- followed by two segments separated by a hyphen.',
    };
  }
  return { kind: 'valid' };
}

const FUNNEL_HERO_ICON = <Icon name="link" size={18} />;

const CHECK_ICON = <Icon name="check" size={14} />;

export function validateCloudflaredHostname(raw: string): KeyValidation {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { kind: 'empty' };
  }
  if (trimmed.length > MAX_FQDN_LENGTH || !CLOUDFLARED_FQDN_RE.test(trimmed)) {
    return {
      kind: 'invalid',
      message: 'Enter a lowercase public hostname like webhooks.example.com (no https:// or path).',
    };
  }
  return { kind: 'valid' };
}

const DEFAULT_HOSTNAME = 'aerial-edge';
const FUNNEL_HOSTNAME_KEY = 'aerial-setup-funnel-hostname';
const CLOUDFLARED_HOSTNAME_KEY = 'aerial-setup-cloudflared-hostname';

function readInitialHostname(): string {
  return safeLocalStorageGet(FUNNEL_HOSTNAME_KEY)?.trim() || DEFAULT_HOSTNAME;
}

function readInitialCloudflaredHostname(): string {
  return safeLocalStorageGet(CLOUDFLARED_HOSTNAME_KEY)?.trim() || '';
}

export default function FunnelStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const setStep = useWizardStore((s) => s.setStep);
  const refreshStatus = useWizardStore((s) => s.refreshStatus);
  const setFunnelPrSkipped = useWizardStore((s) => s.setFunnelPrSkipped);
  const markFunnelSkipped = useWizardStore((s) => s.markFunnelSkipped);
  const webhookProvider = useWizardStore((s) => s.webhookProvider);
  const setWebhookProvider = useWizardStore((s) => s.setWebhookProvider);

  const isTailscaleConfiguredOnServer = Boolean(status?.configured_keys?.['TAILSCALE_AUTHKEY']);
  const isCloudflaredConfiguredOnServer = Boolean(
    status?.configured_keys?.['CLOUDFLARED_TUNNEL_TOKEN'],
  );
  const activeWebhookProvider = resolveActiveWebhookProvider(status, webhookProvider);

  const [provider, setProvider] = useState<WebhookProvider>(
    () => activeWebhookProvider ?? 'tailscale',
  );
  const [authKey, setAuthKey] = useState('');
  const [tunnelToken, setTunnelToken] = useState('');
  const [tailscaleSavedLocally, setTailscaleSavedLocally] = useState(false);
  const [cloudflaredSavedLocally, setCloudflaredSavedLocally] = useState(false);
  const [editing, setEditing] = useState(false);
  const [hostname, setHostname] = useState(readInitialHostname);
  const [savedHostname, setSavedHostname] = useState(readInitialHostname);
  const [cloudflaredHostname, setCloudflaredHostname] = useState(readInitialCloudflaredHostname);
  const [savedCloudflaredHostname, setSavedCloudflaredHostname] = useState(
    readInitialCloudflaredHostname,
  );
  const [submitState, setSubmitState] = useState<SubmitState>({ kind: 'idle' });

  const isTailscaleConfigured = isTailscaleConfiguredOnServer || tailscaleSavedLocally;
  const isCloudflaredConfigured = isCloudflaredConfiguredOnServer || cloudflaredSavedLocally;
  const isConfigured = isTailscaleConfigured || isCloudflaredConfigured;
  const isActiveProviderConfigured =
    provider === 'tailscale' ? isTailscaleConfigured : isCloudflaredConfigured;
  const isCollapsedSaved = isActiveProviderConfigured && !editing;
  const prSkipped = submitState.kind === 'success' && Boolean(submitState.response.pr_skipped);
  const keyValidation: KeyValidation = validateTailscaleAuthKey(authKey);
  const cloudflaredHostnameValidation: KeyValidation =
    validateCloudflaredHostname(cloudflaredHostname);
  const effectiveHostname = hostname.trim() || DEFAULT_HOSTNAME;
  // Only auto-sync Tailscale webhooks when Tailscale Funnel is the active webhook provider.
  const webhookSync = useWebhookSync(
    apiClient,
    provider === 'tailscale' &&
      isCollapsedSaved &&
      !prSkipped &&
      activeWebhookProvider === 'tailscale',
  );
  const shouldPollInfisical = status?.infisical_ready === false && !isConfigured;

  useEffect(() => {
    if (!shouldPollInfisical) return;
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
  }, [refreshStatus, shouldPollInfisical]);

  function handleSelectProvider(next: WebhookProvider): void {
    if (next === provider) return;
    setProvider(next);
    if (submitState.kind === 'error' || submitState.kind === 'success') {
      setSubmitState({ kind: 'idle' });
    }
  }

  function handleSkip(): void {
    markFunnelSkipped();
    setStep(6);
  }

  async function handleCloudflaredSubmit(): Promise<void> {
    const trimmedToken = tunnelToken.trim();
    if (!trimmedToken) {
      setSubmitState({
        kind: 'error',
        message: 'Enter a Cloudflare Tunnel token to continue.',
      });
      return;
    }
    const trimmedHost = cloudflaredHostname.trim();
    const hostValidation = validateCloudflaredHostname(trimmedHost);
    if (hostValidation.kind === 'empty') {
      setSubmitState({
        kind: 'error',
        message: 'Enter a public webhook hostname (for example webhooks.example.com) to continue.',
      });
      return;
    }
    if (hostValidation.kind === 'invalid') {
      setSubmitState({ kind: 'error', message: hostValidation.message });
      return;
    }

    const req: ConfigureAddonRequest = {
      secrets: {
        CLOUDFLARED_TUNNEL_TOKEN: trimmedToken,
      },
      hostname: trimmedHost,
    };

    setSubmitState({ kind: 'submitting' });
    try {
      const response = await apiClient.configureAddon('cloudflared', req);
      safeLocalStorageSet(CLOUDFLARED_HOSTNAME_KEY, trimmedHost);
      webhookSync.cancel();
      setWebhookProvider('cloudflared');
      setTunnelToken('');
      setCloudflaredHostname(trimmedHost);
      setCloudflaredSavedLocally(true);
      setSavedCloudflaredHostname(trimmedHost);
      setEditing(false);
      setFunnelPrSkipped(Boolean(response.pr_skipped));
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 5: true },
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          configured_keys: {
            ...prev.status?.configured_keys,
            CLOUDFLARED_TUNNEL_TOKEN: true,
          },
        },
      }));
      const prUrl = response.pr?.html_url ?? response.pr?.url;
      const isOpenPR = Boolean(prUrl && !response.pr?.direct_commit);
      const successMessage = response.pr_skipped
        ? 'Cloudflare Tunnel token is saved.'
        : isOpenPR
          ? `Saved — Cloudflare Tunnel enabled. Approve the settings update, then set your GitHub App webhook URL to https://${trimmedHost}/webhooks/github using your configured webhook secret.`
          : `Saved — Cloudflare Tunnel enabled. Set your GitHub App webhook URL to https://${trimmedHost}/webhooks/github using your configured webhook secret.`;
      setSubmitState({
        kind: 'success',
        response,
        message: successMessage,
      });
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 503) {
        setSubmitState({
          kind: 'error',
          message:
            'Secret storage is still starting up. You can skip this step for now and enable Cloudflare Tunnel once the cluster finishes booting.',
        });
        return;
      }
      const message = err instanceof Error ? err.message : 'Unable to enable Cloudflare Tunnel.';
      setSubmitState({ kind: 'error', message });
    }
  }

  async function handleSubmit(e: FormEvent): Promise<void> {
    e.preventDefault();
    if (provider === 'cloudflared') {
      await handleCloudflaredSubmit();
      return;
    }
    const trimmedKey = authKey.trim();
    if (!trimmedKey) {
      setSubmitState({ kind: 'error', message: 'Enter a Tailscale auth key (tskey-auth-…) to continue.' });
      return;
    }
    const validation = validateTailscaleAuthKey(trimmedKey);
    if (validation.kind === 'invalid') {
      setSubmitState({ kind: 'error', message: validation.message });
      return;
    }

    const req: ConfigureAddonRequest = {
      secrets: {
        TAILSCALE_AUTHKEY: trimmedKey,
      },
    };
    const trimmedHost = hostname.trim();
    if (trimmedHost) {
      req.hostname = trimmedHost;
    }

    setSubmitState({ kind: 'submitting' });
    try {
      const response = await apiClient.configureAddon('tailscale-funnel', req);
      const canonicalHost = trimmedHost || DEFAULT_HOSTNAME;
      safeLocalStorageSet(FUNNEL_HOSTNAME_KEY, canonicalHost);
      setAuthKey('');
      setHostname(canonicalHost);
      setTailscaleSavedLocally(true);
      setSavedHostname(canonicalHost);
      setEditing(false);
      setFunnelPrSkipped(Boolean(response.pr_skipped));
      useWizardStore.setState((prev) => ({
        completedSteps: { ...prev.completedSteps, 5: true },
        status: {
          ...(prev.status ?? { mode: 'first_boot' as const }),
          configured_keys: {
            ...prev.status?.configured_keys,
            TAILSCALE_AUTHKEY: true,
          },
        },
      }));
      const prUrl = response.pr?.html_url ?? response.pr?.url;
      const isOpenPR = Boolean(prUrl && !response.pr?.direct_commit);
      const successMessage = response.pr_skipped
        ? 'Tailscale Funnel auth key is saved.'
        : isOpenPR
          ? 'Saved — Tailscale Funnel enabled. Approve the settings update to bring your public address online.'
          : 'Saved — Tailscale Funnel enabled. Your public webhook endpoint will come online automatically.';
      setSubmitState({
        kind: 'success',
        response,
        message: successMessage,
      });
      setWebhookProvider('tailscale');
      if (!response.pr_skipped) {
        webhookSync.triggerSync();
      }
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 503) {
        setSubmitState({
          kind: 'error',
          message:
            'Secret storage is still starting up. You can skip this step for now and enable Tailscale Funnel once the cluster finishes booting.',
        });
        return;
      }
      const message = err instanceof Error ? err.message : 'Unable to enable Tailscale Funnel.';
      setSubmitState({ kind: 'error', message });
    }
  }

  return (
    <section aria-labelledby="step-funnel-heading">
      <Card className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-5 text-center">
          {!isConfigured ? (
            <Text as="span" size="xs" weight="semibold" tone="info">
              Optional — recommended
            </Text>
          ) : null}
          <IconBadge
            size="md"
            tone={isConfigured ? 'ok' : 'info'}
            className={isConfigured ? 'mx-auto mb-4 flex' : 'mx-auto mt-3 mb-4 flex'}
            aria-hidden="true"
          >
            {FUNNEL_HERO_ICON}
          </IconBadge>
          <Heading level={1} id="step-funnel-heading" className="mb-3">
            Public Webhooks
          </Heading>
          <Text size="base" tone="muted" className="mx-auto max-w-lg">
            {isCollapsedSaved
              ? 'Your assistant has a secure public HTTPS address for incoming webhooks without exposing private dashboards.'
              : provider === 'cloudflared'
                ? 'Cloudflare Tunnel gives your assistant a secure public HTTPS address for incoming webhooks — without opening inbound firewall ports or exposing private dashboards.'
                : 'Tailscale Funnel gives your assistant a secure public HTTPS address for incoming webhooks — without ever exposing this setup wizard or your private dashboards.'}
          </Text>
        </div>

        {!isCollapsedSaved ? (
          <ToggleGroup
            variant="segmented"
            touchTarget
            value={[provider]}
            onValueChange={(next) => {
              const picked = next[0];
              if (picked === 'tailscale' || picked === 'cloudflared') {
                handleSelectProvider(picked);
              }
            }}
            aria-label="Webhook provider"
            className="mx-auto flex w-full max-w-md gap-1"
          >
            <Toggle value="tailscale" className="flex-1">
              Tailscale Funnel
            </Toggle>
            <Toggle value="cloudflared" className="flex-1">
              Cloudflare Tunnel
            </Toggle>
          </ToggleGroup>
        ) : null}

        {!isConfigured && provider === 'tailscale' ? (
          <div className="grid grid-cols-1 divide-y divide-border rounded-md border border-border bg-canvas sm:grid-cols-2 sm:divide-x sm:divide-y-0">
            <div className="flex min-w-0 flex-col gap-2 p-4">
              <Heading level={2} size="sm">
                Works without Funnel
              </Heading>
              <ul className={COMPARE_LIST_CLASS}>
                <li>
                  <Text as="span" tone="muted">
                    Discord chat, threads, and scheduled reminders
                  </Text>
                </li>
                <li>
                  <Text as="span" tone="muted">
                    AI conversations and background tasks
                  </Text>
                </li>
                <li>
                  <Text as="span" tone="muted">
                    Automatic configuration and update syncing
                  </Text>
                </li>
                <li>
                  <Text as="span" tone="muted">
                    Private web dashboards on your local network
                  </Text>
                </li>
              </ul>
            </div>
            <div className="flex min-w-0 flex-col gap-2 p-4">
              <Heading level={2} size="sm">
                Unlocks with Funnel
              </Heading>
              <ul className={COMPARE_LIST_CLASS}>
                <li>
                  <Text as="span" tone="muted">
                    Instant GitHub PR, CI, and deployment updates
                  </Text>
                </li>
                <li>
                  <Text as="span" tone="muted">
                    Account sign-ins requiring a public callback URL (such as X)
                  </Text>
                </li>
                <li>
                  <Text as="span" tone="muted">
                    Inbound phone calls and SMS text messages
                  </Text>
                </li>
              </ul>
            </div>
          </div>
        ) : null}

        {status?.infisical_ready === false && !isConfigured ? (
          <StatusBanner
            variant="info"
            message={
              provider === 'cloudflared'
                ? 'Secret storage is still initializing. You can skip this step now and enable Cloudflare Tunnel anytime once the cluster finishes booting.'
                : 'Secret storage is still initializing. You can skip this step now and enable Tailscale Funnel anytime once the cluster finishes booting.'
            }
          />
        ) : null}

        {submitState.kind === 'error' ? (
          <StatusBanner variant="error" message={submitState.message} />
        ) : null}

        <form className="flex flex-col gap-3.5" onSubmit={(e) => void handleSubmit(e)}>
          {isCollapsedSaved ? (
            <>
              <Banner
                tone="ok"
                role="status"
                icon={CHECK_ICON}
                action={
                  <Button
                    variant="ghost"
                    size="sm"
                    touchTarget
                    onClick={() => {
                      webhookSync.cancel();
                      setAuthKey('');
                      setTunnelToken('');
                      setHostname(savedHostname);
                      setCloudflaredHostname(savedCloudflaredHostname);
                      setEditing(true);
                      if (submitState.kind === 'error' || submitState.kind === 'success') {
                        setSubmitState({ kind: 'idle' });
                      }
                    }}
                  >
                    Change
                  </Button>
                }
              >
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Text as="span" weight="semibold" tone="ok">
                    {provider === 'cloudflared'
                      ? 'Cloudflare Tunnel enabled'
                      : 'Tailscale Funnel enabled'}
                  </Text>
                  {provider === 'cloudflared' ? (
                    savedCloudflaredHostname ? (
                      <Text as="span" weight="medium" tone="muted" mono>
                        {savedCloudflaredHostname}
                      </Text>
                    ) : null
                  ) : savedHostname !== DEFAULT_HOSTNAME ? (
                    <Text as="span" weight="medium" tone="muted" mono>
                      {savedHostname}
                    </Text>
                  ) : null}
                </div>
              </Banner>

              {submitState.kind === 'success' ? (
                submitState.response.pr_skipped ? (
                  <Banner tone="warn" role="status" aria-live="polite" className="mt-2">
                    <Text className="min-w-0">
                      {provider === 'cloudflared'
                        ? 'Tunnel token saved, though automatic repository setup was skipped. Finish applying the Cloudflare Tunnel settings in your repository to bring the public address online.'
                        : 'Auth key saved, though automatic repository setup was skipped. Finish applying the Tailscale Funnel settings in your repository to bring the public address online.'}
                    </Text>
                  </Banner>
                ) : !submitState.response.pr?.direct_commit &&
                  Boolean(submitState.response.pr?.html_url ?? submitState.response.pr?.url) ? (
                  <Banner tone="ok" role="status" icon={CHECK_ICON} className="mt-1.5">
                    <Text as="span" weight="medium" tone="ok">
                      {submitState.message}{' '}
                      <Link
                        href={submitState.response.pr?.html_url ?? submitState.response.pr?.url}
                        external
                        className="inline-flex items-center gap-1"
                      >
                        View config PR
                        <Icon name="arrow-up-right" size={14} />
                      </Link>
                    </Text>
                  </Banner>
                ) : null
              ) : null}

              {provider === 'tailscale' && !prSkipped ? (
                <WebhookSyncStatus
                  state={webhookSync.state}
                  onRetry={() => webhookSync.triggerSync()}
                />
              ) : provider === 'cloudflared' && !prSkipped ? (
                <Banner tone="info" role="status" aria-live="polite" className="mt-2">
                  <Text className="min-w-0">
                    Cloudflare Tunnel does not auto-update GitHub webhooks. Set your GitHub App
                    webhook URL to{' '}
                    <span className="inline-block max-w-full min-w-0 break-all">
                      <InlineCode>
                        https://{savedCloudflaredHostname || '<your-hostname>'}/webhooks/github
                      </InlineCode>
                    </span>{' '}
                    using the same webhook secret configured in your cluster (
                    <InlineCode>GITHUB_WEBHOOK_SECRET</InlineCode>).
                  </Text>
                </Banner>
              ) : null}
            </>
          ) : provider === 'cloudflared' ? (
            <>
              <Field.Root className="gap-1.5">
                <Field.Label htmlFor="cloudflared-tunnel-token">
                  Cloudflare Tunnel Token
                </Field.Label>
                <PasswordField.Root>
                  <PasswordField.Group>
                    <PasswordField.Input
                      id="cloudflared-tunnel-token"
                      value={tunnelToken}
                      onChange={(e) => {
                        setTunnelToken(e.target.value);
                        if (submitState.kind === 'error' || submitState.kind === 'success') {
                          setSubmitState({ kind: 'idle' });
                        }
                      }}
                      placeholder="eyJ…"
                      autoComplete="off"
                    />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
              </Field.Root>

              <Field.Root className="gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Field.Label htmlFor="cloudflared-hostname">
                    Public Webhook Hostname
                  </Field.Label>
                  {cloudflaredHostnameValidation.kind === 'valid' ? (
                    <Text as="span" size="xs" weight="semibold" tone="ok" className="inline-flex items-center gap-1.5">
                      <StatusDot tone="ok" />
                      Valid hostname
                    </Text>
                  ) : null}
                </div>
                <Field.Control
                  id="cloudflared-hostname"
                  type="text"
                  value={cloudflaredHostname}
                  onChange={(e) => {
                    const next = e.target.value;
                    setCloudflaredHostname(next);
                    const trimmed = next.trim();
                    if (trimmed) {
                      safeLocalStorageSet(CLOUDFLARED_HOSTNAME_KEY, trimmed);
                    } else {
                      safeLocalStorageRemove(CLOUDFLARED_HOSTNAME_KEY);
                    }
                    if (submitState.kind === 'error' || submitState.kind === 'success') {
                      setSubmitState({ kind: 'idle' });
                    }
                  }}
                  placeholder="webhooks.example.com"
                  autoComplete="off"
                  aria-invalid={cloudflaredHostnameValidation.kind === 'invalid'}
                  aria-describedby={
                    cloudflaredHostnameValidation.kind === 'invalid'
                      ? 'cloudflared-hostname-error'
                      : undefined
                  }
                />
                {cloudflaredHostnameValidation.kind === 'invalid' ? (
                  <Banner
                    id="cloudflared-hostname-error"
                    tone="danger"
                    role="alert"
                    className="mt-1"
                  >
                    {cloudflaredHostnameValidation.message}
                  </Banner>
                ) : null}
              </Field.Root>

              <Disclosure summary="Need help creating a Cloudflare Tunnel?">
                <ol className="mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5">
                  <li>
                    Open{' '}
                    <Link href="https://one.dash.cloudflare.com/" external>
                      Cloudflare Zero Trust
                    </Link>{' '}
                    and go to{' '}
                    <strong>
                      Networks{' '}
                      <span className="inline-flex align-middle">
                        <Icon name="arrow-right" size={12} />
                      </span>{' '}
                      Tunnels
                    </strong>
                    .
                  </li>
                  <li>
                    Click <strong>Create Tunnel</strong>, choose <strong>Cloudflared</strong>, and
                    name it (for example <strong>aerial-webhooks</strong>).
                  </li>
                  <li>
                    Copy the connector token from the install command and paste it into{' '}
                    <strong>Cloudflare Tunnel Token</strong> above. In the tunnel&apos;s{' '}
                    <strong>Public Hostname</strong> route, match the hostname above and set the
                    service URL to{' '}
                    <span className="inline-block max-w-full min-w-0 break-all">
                      <InlineCode>
                        http://edge-gateway-nginx.default.svc.cluster.local:4021
                      </InlineCode>
                    </span>
                    .
                  </li>
                </ol>
              </Disclosure>
            </>
          ) : (
            <>
              <Field.Root className="gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Field.Label htmlFor="tailscale-authkey">
                    Tailscale Auth Key
                  </Field.Label>
                  {keyValidation.kind === 'valid' ? (
                    <Text as="span" size="xs" weight="semibold" tone="ok" className="inline-flex items-center gap-1.5">
                      <StatusDot tone="ok" />
                      Valid format
                    </Text>
                  ) : null}
                </div>
                <PasswordField.Root>
                  <PasswordField.Group
                    data-invalid={keyValidation.kind === 'invalid' ? '' : undefined}
                  >
                    <PasswordField.Input
                      id="tailscale-authkey"
                      value={authKey}
                      onChange={(e) => {
                        setAuthKey(e.target.value);
                        if (submitState.kind === 'error' || submitState.kind === 'success') {
                          setSubmitState({ kind: 'idle' });
                        }
                      }}
                      placeholder="tskey-auth-…"
                      autoComplete="off"
                      aria-invalid={keyValidation.kind === 'invalid'}
                      aria-describedby={
                        keyValidation.kind === 'invalid'
                          ? 'tailscale-authkey-error'
                          : keyValidation.kind === 'valid'
                            ? 'tailscale-authkey-valid'
                            : undefined
                      }
                    />
                    <PasswordField.Toggle />
                  </PasswordField.Group>
                </PasswordField.Root>
                {keyValidation.kind === 'invalid' ? (
                  <Banner
                    id="tailscale-authkey-error"
                    tone="danger"
                    role="alert"
                    className="mt-1"
                  >
                    {keyValidation.message}
                  </Banner>
                ) : keyValidation.kind === 'valid' ? (
                  <Banner
                    id="tailscale-authkey-valid"
                    tone="ok"
                    role="status"
                    icon={CHECK_ICON}
                    className="mt-1.5"
                  >
                    <Text as="span" weight="medium" tone="ok">
                      Auth key format looks good — click{' '}
                      {isConfigured ? 'Save Auth Key' : 'Enable Tailscale Funnel'} to save.
                    </Text>
                  </Banner>
                ) : null}
              </Field.Root>

              <Disclosure summary="Need help getting a Tailscale auth key?">
                <Text tone="muted" className="mt-2.5">
                  New to Tailscale? A free account works out of the box.
                </Text>
                <ol className="mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5">
                  <li>
                    <strong>Sign in &amp; enable HTTPS:</strong> Open{' '}
                    <Link href="https://login.tailscale.com/admin/dns" external>
                      Tailscale DNS
                    </Link>
                    , make sure <strong>MagicDNS</strong> is on, then click <strong>Enable HTTPS</strong> under{' '}
                    <strong>HTTPS Certificates</strong>. (
                    <Link href="https://tailscale.com/docs/how-to/set-up-https-certificates" external>
                      HTTPS guide
                    </Link>
                    )
                  </li>
                  <li>
                    <strong>Create an auth key:</strong> Open{' '}
                    <Link href="https://login.tailscale.com/admin/settings/keys" external>
                      Tailscale Keys
                    </Link>
                    , click <strong>Generate auth key</strong>, turn <strong>Reusable</strong> on, leave the other toggles
                    as they are, and click <strong>Generate key</strong>. (
                    <Link href="https://tailscale.com/docs/features/access-control/auth-keys" external>
                      Auth keys guide
                    </Link>
                    )
                  </li>
                  <li>
                    <strong>Paste the key above &amp; approve Funnel:</strong> Copy the key starting with{' '}
                    <InlineCode>tskey-auth-</InlineCode> (Tailscale only shows it once) and paste it into{' '}
                    <strong>Tailscale Auth Key</strong> above. If Funnel isn&apos;t enabled on your tailnet yet, a
                    one-click approval link will appear below after saving. (
                    <Link href="https://tailscale.com/docs/features/tailscale-funnel" external>
                      Funnel guide
                    </Link>
                    )
                  </li>
                </ol>
              </Disclosure>

              <Disclosure summary={`Advanced — ${effectiveHostname}`}>
                <div className="mt-3 flex flex-col gap-3">
                  <Field.Root className="gap-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Field.Label htmlFor="tailscale-hostname">
                        Funnel Hostname (optional)
                      </Field.Label>
                      <Text as="span" size="xs" tone="muted">
                        Defaults to {DEFAULT_HOSTNAME}
                      </Text>
                    </div>
                    <Field.Control
                      id="tailscale-hostname"
                      type="text"
                      value={hostname}
                      onChange={(e) => {
                        const next = e.target.value;
                        setHostname(next);
                        const trimmed = next.trim();
                        if (trimmed) {
                          safeLocalStorageSet(FUNNEL_HOSTNAME_KEY, trimmed);
                        } else {
                          safeLocalStorageRemove(FUNNEL_HOSTNAME_KEY);
                        }
                      }}
                      placeholder={DEFAULT_HOSTNAME}
                      autoComplete="off"
                    />
                  </Field.Root>
                </div>
              </Disclosure>
            </>
          )}

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button
              variant="ghost"
              touchTarget
              onClick={() => setStep(4)}
            >
              <Icon name="arrow-left" size={14} />
              Back
            </Button>
            <div className="flex flex-wrap items-center gap-2">
              {isCollapsedSaved ? (
                <Button
                  variant="primary"
                  touchTarget
                  onClick={() => setStep(6)}
                >
                  Continue
                  <Icon name="arrow-right" size={14} />
                </Button>
              ) : !isConfigured ? (
                (provider === 'cloudflared'
                  ? tunnelToken.trim() === '' && cloudflaredHostname.trim() === ''
                  : authKey.trim() === '') ? (
                  <Button
                    variant="secondary"
                    touchTarget
                    onClick={handleSkip}
                  >
                    Skip for now
                    <Icon name="arrow-right" size={14} />
                  </Button>
                ) : (
                  <Button
                    type="submit"
                    variant="primary"
                    touchTarget
                    disabled={
                      submitState.kind === 'submitting' ||
                      (provider === 'cloudflared'
                        ? cloudflaredHostnameValidation.kind === 'invalid'
                        : keyValidation.kind === 'invalid')
                    }
                  >
                    {submitState.kind === 'submitting'
                      ? 'Enabling…'
                      : provider === 'cloudflared'
                        ? 'Enable Cloudflare Tunnel'
                        : 'Enable Tailscale Funnel'}
                  </Button>
                )
              ) : (
                <>
                  <Button
                    variant="ghost"
                    touchTarget
                    onClick={() => {
                      setAuthKey('');
                      setTunnelToken('');
                      setHostname(savedHostname);
                      setCloudflaredHostname(savedCloudflaredHostname);
                      safeLocalStorageSet(FUNNEL_HOSTNAME_KEY, savedHostname);
                      if (savedCloudflaredHostname) {
                        safeLocalStorageSet(CLOUDFLARED_HOSTNAME_KEY, savedCloudflaredHostname);
                      } else {
                        safeLocalStorageRemove(CLOUDFLARED_HOSTNAME_KEY);
                      }
                      if (activeWebhookProvider) {
                        setProvider(activeWebhookProvider);
                      }
                      setEditing(false);
                      setSubmitState({ kind: 'idle' });
                    }}
                  >
                    Cancel
                  </Button>
                  <Button
                    type="submit"
                    variant="primary"
                    touchTarget
                    disabled={
                      submitState.kind === 'submitting' ||
                      (provider === 'cloudflared'
                        ? cloudflaredHostnameValidation.kind === 'invalid'
                        : keyValidation.kind === 'invalid')
                    }
                  >
                    {submitState.kind === 'submitting'
                      ? 'Enabling…'
                      : provider === 'cloudflared'
                        ? isCloudflaredConfigured
                          ? 'Save Tunnel Token'
                          : 'Enable Cloudflare Tunnel'
                        : isTailscaleConfigured
                          ? 'Save Auth Key'
                          : 'Enable Tailscale Funnel'}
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
