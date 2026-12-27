import { Badge, Button, Card, Field } from '@aerial/ui';
import { useEffect, useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import type { ConfigureAddonRequest, ConfigureAddonResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { WebhookSyncStatus } from '../components/WebhookSyncStatus';
import { useWebhookSync } from '../hooks/useWebhookSync';
import {
  safeLocalStorageGet,
  safeLocalStorageRemove,
  safeLocalStorageSet,
  useWizardStore,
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

const CARD_SHELL_CLASS =
  'w-full gap-[1.125rem] rounded-[20px] px-[18px] pt-6 pb-5 sm:rounded-[26px] sm:px-9 sm:pt-[38px] sm:pb-[30px]';

const HERO_TITLE_CLASS =
  "m-0 mb-3 font-['SF_Pro_Display',-apple-system,BlinkMacSystemFont,'Segoe_UI',Roboto,Inter,sans-serif] text-[1.55rem] leading-[1.15] font-semibold tracking-[-0.03em] text-ink sm:text-[2rem]";

const DISCLOSURE_CLASS =
  "rounded-xl border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-3.5 py-[11px] shadow-[var(--ae-card-highlight)] [&>summary]:flex [&>summary]:cursor-pointer [&>summary]:list-none [&>summary]:items-center [&>summary]:justify-between [&>summary]:text-[0.85rem] [&>summary]:font-semibold [&>summary]:text-[var(--ae-subtle-ink)] [&>summary::-webkit-details-marker]:hidden [&>summary::after]:inline-block [&>summary::after]:origin-center [&>summary::after]:text-[1.15rem] [&>summary::after]:leading-none [&>summary::after]:font-medium [&>summary::after]:text-[var(--ae-subtle-ink)] [&>summary::after]:content-['›'] [&>summary::after]:transition-[transform,color] [&>summary::after]:duration-[180ms] [&>summary::after]:ease-[cubic-bezier(0.22,1,0.36,1)] [&[open]>summary::after]:rotate-90 motion-reduce:[&>summary::after]:transition-none";

const STEP_INPUT_BASE =
  'h-auto rounded-[10px] border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-[13px] py-[11px] text-[0.93rem] text-ink';

const COMPARE_CARD_CLASS =
  'flex min-w-0 flex-col gap-2 rounded-[14px] border-[0.5px] border-[var(--ae-hairline)] bg-[var(--ae-inset-fill)] px-4 py-3.5 shadow-[var(--ae-card-highlight)]';

const COMPARE_LIST_CLASS =
  'm-0 flex list-disc flex-col gap-[5px] pl-[18px] text-[0.82rem] leading-[1.4] text-[var(--ae-subtle-ink)]';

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

const FUNNEL_HERO_ICON = (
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
    <circle cx="12" cy="12" r="9" />
    <path d="M3.6 9h16.8" />
    <path d="M3.6 15h16.8" />
    <path d="M12 3a13.5 13.5 0 0 1 0 18" />
    <path d="M12 3a13.5 13.5 0 0 0 0 18" />
  </svg>
);

const CHECK_ICON = (
  <svg
    width="14"
    height="14"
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

const DEFAULT_HOSTNAME = 'aerial-edge';
const FUNNEL_HOSTNAME_KEY = 'aerial-setup-funnel-hostname';

function readInitialHostname(): string {
  return safeLocalStorageGet(FUNNEL_HOSTNAME_KEY)?.trim() || DEFAULT_HOSTNAME;
}

export default function FunnelStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const setStep = useWizardStore((s) => s.setStep);
  const refreshStatus = useWizardStore((s) => s.refreshStatus);
  const setFunnelPrSkipped = useWizardStore((s) => s.setFunnelPrSkipped);
  const markFunnelSkipped = useWizardStore((s) => s.markFunnelSkipped);

  const isConfiguredOnServer = Boolean(status?.configured_keys?.['TAILSCALE_AUTHKEY']);

  const [authKey, setAuthKey] = useState('');
  const [savedLocally, setSavedLocally] = useState(false);
  const [editing, setEditing] = useState(false);
  const [hostname, setHostname] = useState(readInitialHostname);
  const [savedHostname, setSavedHostname] = useState(readInitialHostname);
  const [submitState, setSubmitState] = useState<SubmitState>({ kind: 'idle' });

  const isConfigured = isConfiguredOnServer || savedLocally;
  const isCollapsedSaved = isConfigured && !editing;
  const prSkipped = submitState.kind === 'success' && Boolean(submitState.response.pr_skipped);
  const keyValidation: KeyValidation = validateTailscaleAuthKey(authKey);
  const effectiveHostname = hostname.trim() || DEFAULT_HOSTNAME;
  const webhookSync = useWebhookSync(apiClient, isCollapsedSaved && !prSkipped);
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

  const inputClassName =
    keyValidation.kind === 'invalid'
      ? `form-input-danger ${STEP_INPUT_BASE} border-danger/55 bg-danger/8 focus-visible:border-danger focus-visible:ring-danger/40`
      : keyValidation.kind === 'valid'
        ? `form-input-ok ${STEP_INPUT_BASE} border-ok/55 bg-ok/10 focus-visible:border-ok focus-visible:ring-ok/40`
        : STEP_INPUT_BASE;

  function handleSkip(): void {
    markFunnelSkipped();
    setStep(6);
  }

  async function handleSubmit(e: FormEvent): Promise<void> {
    e.preventDefault();
    const trimmedKey = authKey.trim();
    if (!trimmedKey) {
      setSubmitState({ kind: 'error', message: 'Enter a Tailscale auth key (tskey-auth-...) to continue.' });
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
      setSavedLocally(true);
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
      <Card variant="glass" className={CARD_SHELL_CLASS}>
        <div className="my-2 mb-[22px] text-center">
          {!isConfigured ? (
            <Badge
              tone="info"
              size="sm"
              className="border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-info"
            >
              Optional · Recommended
            </Badge>
          ) : null}
          <div
            className={`mx-auto mb-[18px] grid size-16 place-items-center rounded-[20px] ${
              isConfigured ? 'bg-ok/14 text-ok' : 'mt-3 bg-info/14 text-info'
            }`}
            aria-hidden="true"
          >
            {FUNNEL_HERO_ICON}
          </div>
          <h1 id="step-funnel-heading" className={HERO_TITLE_CLASS}>
            Public Webhooks
          </h1>
          <p className="mx-auto my-0 max-w-[480px] text-[0.94rem] text-[var(--ae-subtle-ink)]">
            {isConfigured
              ? 'Your assistant has a secure public HTTPS address for incoming webhooks without exposing private dashboards.'
              : 'Tailscale Funnel gives your assistant a secure public HTTPS address for incoming webhooks — without ever exposing this setup wizard or your private dashboards.'}
          </p>
        </div>

        {!isConfigured ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className={COMPARE_CARD_CLASS}>
              <h2 className="m-0 text-[0.9rem] font-semibold tracking-[-0.015em] text-ink">
                Works without Funnel
              </h2>
              <ul className={COMPARE_LIST_CLASS}>
                <li>Discord chat, threads, and scheduled reminders</li>
                <li>AI conversations and background tasks</li>
                <li>Automatic configuration and update syncing</li>
                <li>Private web dashboards on your local network</li>
              </ul>
            </div>
            <div className={`${COMPARE_CARD_CLASS} border-info/36 bg-info/8`}>
              <h2 className="m-0 text-[0.9rem] font-semibold tracking-[-0.015em] text-ink">
                Unlocks with Funnel
              </h2>
              <ul className={COMPARE_LIST_CLASS}>
                <li>Instant GitHub PR, CI, and deployment updates</li>
                <li>Account sign-ins requiring a public callback URL (such as X)</li>
                <li>Inbound phone calls and SMS text messages</li>
              </ul>
            </div>
          </div>
        ) : null}

        {status?.infisical_ready === false && !isConfigured ? (
          <StatusBanner
            variant="info"
            message="Secret storage is still initializing. You can skip this step now and enable Tailscale Funnel anytime once the cluster finishes booting."
          />
        ) : null}

        {submitState.kind === 'error' ? (
          <StatusBanner variant="error" message={submitState.message} />
        ) : null}

        <form className="flex flex-col gap-3.5" onSubmit={(e) => void handleSubmit(e)}>
          {isCollapsedSaved ? (
            <>
              <div
                className="flex items-center justify-between gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-3.5 py-2.5"
                role="status"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <span
                    className="inline-flex size-6 shrink-0 items-center justify-center rounded-full border border-ok/45 bg-ok/16 text-[0.85rem] font-bold text-ok tabular-nums"
                    aria-hidden="true"
                  >
                    {CHECK_ICON}
                  </span>
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="text-[0.88rem] font-semibold text-ok">Tailscale Funnel enabled</span>
                    {savedHostname !== DEFAULT_HOSTNAME ? (
                      <span className="font-mono text-[0.8rem] font-medium text-ink-muted">{savedHostname}</span>
                    ) : null}
                  </div>
                </div>
                <Button
                  variant="ghost"
                  size="sm"
                  className="rounded-full text-[0.78rem] font-semibold text-ink-muted hover:bg-transparent hover:text-accent"
                  onClick={() => {
                    webhookSync.cancel();
                    setAuthKey('');
                    setHostname(savedHostname);
                    setEditing(true);
                    if (submitState.kind === 'error' || submitState.kind === 'success') {
                      setSubmitState({ kind: 'idle' });
                    }
                  }}
                >
                  Change
                </Button>
              </div>

              {submitState.kind === 'success' ? (
                submitState.response.pr_skipped ? (
                  <div
                    className="mt-2 flex items-start gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-warn bg-warn/10 px-3.5 py-[11px] text-[0.82rem] leading-[1.45] text-ink"
                    role="status"
                    aria-live="polite"
                  >
                    <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                      <p className="m-0 min-w-0">
                        Auth key saved, though automatic repository setup was skipped. Finish applying
                        the Tailscale Funnel settings in your repository to bring the public address
                        online.
                      </p>
                    </div>
                  </div>
                ) : !submitState.response.pr?.direct_commit &&
                  Boolean(submitState.response.pr?.html_url ?? submitState.response.pr?.url) ? (
                  <div className="mt-1.5 flex items-center gap-2 text-[0.82rem] leading-[1.4] font-medium text-ok" role="status">
                    <span className="shrink-0">{CHECK_ICON}</span>
                    <span>
                      {submitState.message}{' '}
                      <a
                        href={submitState.response.pr?.html_url ?? submitState.response.pr?.url}
                        target="_blank"
                        rel="noreferrer"
                      >
                        View config PR ↗
                      </a>
                    </span>
                  </div>
                ) : null
              ) : null}

              {!prSkipped ? (
                <WebhookSyncStatus
                  state={webhookSync.state}
                  onRetry={() => webhookSync.triggerSync()}
                />
              ) : null}
            </>
          ) : (
            <>
              <Field.Root className="gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Field.Label
                    htmlFor="tailscale-authkey"
                    className="text-[0.85rem] font-semibold text-ink"
                  >
                    Tailscale Auth Key
                  </Field.Label>
                  {keyValidation.kind === 'valid' ? (
                    <Badge
                      tone="ok"
                      size="sm"
                      className="gap-[5px] border-0 bg-transparent dark:bg-transparent p-0 text-[0.74rem] font-semibold text-ok before:size-1.5 before:shrink-0 before:rounded-full before:bg-ok before:content-['']"
                    >
                      {CHECK_ICON}
                      Valid format
                    </Badge>
                  ) : null}
                </div>
                <Field.Control
                  id="tailscale-authkey"
                  type="password"
                  className={inputClassName}
                  value={authKey}
                  onChange={(e) => {
                    setAuthKey(e.target.value);
                    if (submitState.kind === 'error' || submitState.kind === 'success') {
                      setSubmitState({ kind: 'idle' });
                    }
                  }}
                  placeholder="tskey-auth-..."
                  autoComplete="off"
                  aria-invalid={keyValidation.kind === 'invalid'}
                />
                {keyValidation.kind === 'invalid' ? (
                  <p className="mt-1 mb-0 text-[0.82rem] leading-[1.4] font-medium text-danger" role="alert">
                    {keyValidation.message}
                  </p>
                ) : keyValidation.kind === 'valid' ? (
                  <div className="mt-1.5 flex items-center gap-2 text-[0.82rem] leading-[1.4] font-medium text-ok" role="status">
                    <span className="shrink-0">{CHECK_ICON}</span>
                    <span>
                      Auth key format looks good — click{' '}
                      {isConfigured ? 'Save Auth Key' : 'Enable Tailscale Funnel'} to save.
                    </span>
                  </div>
                ) : null}
              </Field.Root>

              <details className={DISCLOSURE_CLASS}>
                <summary>Need help getting a Tailscale auth key?</summary>
                <p className="mt-2.5 mb-0 text-[0.82rem] leading-[1.45] text-[var(--ae-subtle-ink)]">
                  New to Tailscale? A free account works out of the box.
                </p>
                <ol className="mt-2.5 mb-0.5 flex list-decimal flex-col gap-1.5 pl-5 text-[0.85rem] text-[var(--ae-subtle-ink)]">
                  <li>
                    <strong>Sign in &amp; enable HTTPS:</strong> Open{' '}
                    <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noreferrer">
                      Tailscale DNS
                    </a>
                    , make sure <strong>MagicDNS</strong> is on, then click <strong>Enable HTTPS</strong> under{' '}
                    <strong>HTTPS Certificates</strong>. (
                    <a
                      href="https://tailscale.com/docs/how-to/set-up-https-certificates"
                      target="_blank"
                      rel="noreferrer"
                    >
                      HTTPS guide
                    </a>
                    )
                  </li>
                  <li>
                    <strong>Create an auth key:</strong> Open{' '}
                    <a href="https://login.tailscale.com/admin/settings/keys" target="_blank" rel="noreferrer">
                      Tailscale Keys
                    </a>
                    , click <strong>Generate auth key</strong>, turn <strong>Reusable</strong> on, leave the other toggles
                    as they are, and click <strong>Generate key</strong>. (
                    <a
                      href="https://tailscale.com/docs/features/access-control/auth-keys"
                      target="_blank"
                      rel="noreferrer"
                    >
                      Auth keys guide
                    </a>
                    )
                  </li>
                  <li>
                    <strong>Paste the key above &amp; approve Funnel:</strong> Copy the key starting with{' '}
                    <code>tskey-auth-</code> (Tailscale only shows it once) and paste it into{' '}
                    <strong>Tailscale Auth Key</strong> above. If Funnel isn&apos;t enabled on your tailnet yet, a
                    one-click approval link will appear below after saving. (
                    <a href="https://tailscale.com/docs/features/tailscale-funnel" target="_blank" rel="noreferrer">
                      Funnel guide
                    </a>
                    )
                  </li>
                </ol>
              </details>

              <details className={DISCLOSURE_CLASS}>
                <summary>Advanced · {effectiveHostname}</summary>
                <div className="mt-3 flex flex-col gap-3">
                  <Field.Root className="gap-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Field.Label
                        htmlFor="tailscale-hostname"
                        className="text-[0.85rem] font-semibold text-ink"
                      >
                        Funnel Hostname (optional)
                      </Field.Label>
                      <span className="text-[0.74rem] text-[var(--ae-subtle-ink)]">
                        Defaults to {DEFAULT_HOSTNAME}
                      </span>
                    </div>
                    <Field.Control
                      id="tailscale-hostname"
                      type="text"
                      className={STEP_INPUT_BASE}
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
              </details>
            </>
          )}

          <div className="mt-3 flex flex-wrap items-center justify-between gap-2.5 pt-2">
            <Button
              variant="ghost"
              className="h-auto rounded-full px-5 py-2.5 text-[0.9rem] font-semibold text-ink-muted hover:border-[var(--ae-hairline)] hover:bg-transparent hover:text-ink"
              onClick={() => setStep(4)}
            >
              ← Back
            </Button>
            <div className="flex flex-wrap items-center gap-2">
              {isCollapsedSaved ? (
                <Button
                  variant="primary"
                  className="h-auto rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-94 hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]"
                  onClick={() => setStep(6)}
                >
                  Continue →
                </Button>
              ) : !isConfigured ? (
                authKey.trim() === '' ? (
                  <Button
                    variant="secondary"
                    className="h-auto rounded-full border-[0.5px] border-[var(--ae-hairline)] bg-surface-elevated px-5 py-2.5 text-[0.9rem] font-semibold text-ink hover:border-accent/60"
                    onClick={handleSkip}
                  >
                    Skip for now →
                  </Button>
                ) : (
                  <Button
                    type="submit"
                    variant="primary"
                    className="h-auto rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-94 hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]"
                    disabled={submitState.kind === 'submitting' || keyValidation.kind === 'invalid'}
                  >
                    {submitState.kind === 'submitting' ? 'Enabling...' : 'Enable Tailscale Funnel'}
                  </Button>
                )
              ) : (
                <>
                  <Button
                    variant="ghost"
                    className="h-auto rounded-full px-5 py-2.5 text-[0.9rem] font-semibold text-ink-muted hover:border-[var(--ae-hairline)] hover:bg-transparent hover:text-ink"
                    onClick={() => {
                      setAuthKey('');
                      setHostname(savedHostname);
                      safeLocalStorageSet(FUNNEL_HOSTNAME_KEY, savedHostname);
                      setEditing(false);
                      setSubmitState({ kind: 'idle' });
                    }}
                  >
                    Cancel
                  </Button>
                  <Button
                    type="submit"
                    variant="primary"
                    className="h-auto rounded-full border-[0.5px] border-accent/85 bg-accent px-5 py-2.5 text-[0.9rem] font-semibold text-canvas shadow-[0_6px_18px_rgb(var(--ae-accent-rgb)/0.28),0_1px_3px_rgb(0_0_0/0.14)] hover:opacity-94 hover:shadow-[0_8px_22px_rgb(var(--ae-accent-rgb)/0.34),0_2px_4px_rgb(0_0_0/0.16)]"
                    disabled={submitState.kind === 'submitting' || keyValidation.kind === 'invalid'}
                  >
                    {submitState.kind === 'submitting' ? 'Enabling...' : 'Save Auth Key'}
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
