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
      ? 'form-input form-input-danger'
      : keyValidation.kind === 'valid'
        ? 'form-input form-input-ok'
        : 'form-input';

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
    <section className="screen-card" aria-labelledby="step-funnel-heading">
      <div className="screen-hero">
        {!isConfigured ? <span className="badge badge-info">Optional · Recommended</span> : null}
        <div
          className={`hero-badge ${isConfigured ? 'hero-badge-ok' : 'hero-badge-info'}`}
          aria-hidden="true"
          style={!isConfigured ? { marginTop: '12px' } : undefined}
        >
          {FUNNEL_HERO_ICON}
        </div>
        <h1 id="step-funnel-heading" className="screen-title">
          Public Webhooks
        </h1>
        <p className="screen-subtitle">
          {isConfigured
            ? 'Your assistant has a secure public HTTPS address for incoming webhooks without exposing private dashboards.'
            : 'Tailscale Funnel gives your assistant a secure public HTTPS address for incoming webhooks — without ever exposing this setup wizard or your private dashboards.'}
        </p>
      </div>

      {!isConfigured ? (
        <div className="funnel-compare-grid">
          <div className="funnel-compare-card">
            <h2 className="funnel-compare-title">Works without Funnel</h2>
            <ul className="funnel-compare-list">
              <li>Discord chat, threads, and scheduled reminders</li>
              <li>AI conversations and background tasks</li>
              <li>Automatic configuration and update syncing</li>
              <li>Private web dashboards on your local network</li>
            </ul>
          </div>
          <div className="funnel-compare-card funnel-compare-card-accent">
            <h2 className="funnel-compare-title">Unlocks with Funnel</h2>
            <ul className="funnel-compare-list">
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

      <form className="form-surface" onSubmit={(e) => void handleSubmit(e)}>
        {isCollapsedSaved ? (
          <>
            <div
              className="flex items-center justify-between gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-ok bg-ok/10 px-3.5 py-2.5"
              role="status"
            >
              <div className="flex min-w-0 items-center gap-2.5">
                <span className="gh-step-num done" aria-hidden="true">
                  {CHECK_ICON}
                </span>
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="text-[0.88rem] font-semibold text-ok">Tailscale Funnel enabled</span>
                  {savedHostname !== DEFAULT_HOSTNAME ? (
                    <span className="font-mono text-[0.8rem] font-medium text-ink-muted">{savedHostname}</span>
                  ) : null}
                </div>
              </div>
              <button
                type="button"
                className="text-link-btn text-[0.78rem]! text-ink-muted!"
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
              </button>
            </div>

            {submitState.kind === 'success' ? (
              submitState.response.pr_skipped ? (
                <div className="webhook-sync-box webhook-sync-warn" role="status" aria-live="polite">
                  <div className="webhook-sync-body">
                    <p className="webhook-sync-text">
                      Auth key saved, though automatic repository setup was skipped. Finish applying
                      the Tailscale Funnel settings in your repository to bring the public address
                      online.
                    </p>
                  </div>
                </div>
              ) : !submitState.response.pr?.direct_commit &&
                Boolean(submitState.response.pr?.html_url ?? submitState.response.pr?.url) ? (
                <div className="field-inline-ok" role="status">
                  {CHECK_ICON}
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
            <div className="field">
              <div className="field-label-row">
                <label className="form-label" htmlFor="tailscale-authkey">
                  Tailscale Auth Key
                </label>
                {keyValidation.kind === 'valid' ? (
                  <span className="badge badge-ok">
                    {CHECK_ICON}
                    Valid format
                  </span>
                ) : null}
              </div>
              <input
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
                <p className="field-inline-error" role="alert">
                  {keyValidation.message}
                </p>
              ) : keyValidation.kind === 'valid' ? (
                <div className="field-inline-ok" role="status">
                  {CHECK_ICON}
                  <span>
                    Auth key format looks good — click{' '}
                    {isConfigured ? 'Save Auth Key' : 'Enable Tailscale Funnel'} to save.
                  </span>
                </div>
              ) : null}
            </div>

            <details className="help-disclosure">
              <summary>Need help getting a Tailscale auth key?</summary>
              <p className="gh-step-sub" style={{ marginTop: '10px' }}>
                New to Tailscale? A free account works out of the box.
              </p>
              <ol className="help-steps">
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

            <details className="advanced-disclosure">
              <summary>Advanced · {effectiveHostname}</summary>
              <div className="advanced-body">
                <div className="field">
                  <div className="field-label-row">
                    <label className="form-label" htmlFor="tailscale-hostname">
                      Funnel Hostname (optional)
                    </label>
                    <span className="hint-chip">Defaults to {DEFAULT_HOSTNAME}</span>
                  </div>
                  <input
                    id="tailscale-hostname"
                    type="text"
                    className="form-input"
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
                </div>
              </div>
            </details>
          </>
        )}

        <div className="screen-footer">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(4)}>
            ← Back
          </button>
          <div className="footer-right">
            {isCollapsedSaved ? (
              <button type="button" className="btn btn-primary" onClick={() => setStep(6)}>
                Continue →
              </button>
            ) : !isConfigured ? (
              authKey.trim() === '' ? (
                <button type="button" className="btn btn-secondary" onClick={handleSkip}>
                  Skip for now →
                </button>
              ) : (
                <button
                  type="submit"
                  className="btn btn-primary"
                  disabled={submitState.kind === 'submitting' || keyValidation.kind === 'invalid'}
                >
                  {submitState.kind === 'submitting' ? 'Enabling...' : 'Enable Tailscale Funnel'}
                </button>
              )
            ) : (
              <>
                <button
                  type="button"
                  className="btn btn-ghost"
                  onClick={() => {
                    setAuthKey('');
                    setHostname(savedHostname);
                    safeLocalStorageSet(FUNNEL_HOSTNAME_KEY, savedHostname);
                    setEditing(false);
                    setSubmitState({ kind: 'idle' });
                  }}
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  className="btn btn-primary"
                  disabled={submitState.kind === 'submitting' || keyValidation.kind === 'invalid'}
                >
                  {submitState.kind === 'submitting' ? 'Enabling...' : 'Save Auth Key'}
                </button>
              </>
            )}
          </div>
        </div>
      </form>
    </section>
  );
}
