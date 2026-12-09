import { useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import type { ConfigureAddonRequest, ConfigureAddonResponse } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';

type SubmitState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; response: ConfigureAddonResponse; message: string }
  | { kind: 'error'; message: string };

const FUNNEL_HERO_ICON = (
  <svg
    width="30"
    height="30"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.8"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <circle cx="12" cy="12" r="9" />
    <path d="M3.6 9h16.8" />
    <path d="M3.6 15h16.8" />
    <path d="M12 3a13.5 13.5 0 0 1 0 18" />
    <path d="M12 3a13.5 13.5 0 0 0 0 18" />
  </svg>
);

const CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path
      d="M2.5 7.2L5.5 10.2L11.5 3.8"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const DEFAULT_HOSTNAME = 'aerial-edge';

export default function FunnelStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const setStep = useWizardStore((s) => s.setStep);
  const markFunnelSkipped = useWizardStore((s) => s.markFunnelSkipped);

  const isConfiguredOnServer = Boolean(status?.configured_keys?.['TAILSCALE_AUTHKEY']);
  const isFirstBoot = status?.mode !== 'day2';

  const [showRotateForm, setShowRotateForm] = useState(false);
  const [authKey, setAuthKey] = useState('');
  const [hostname, setHostname] = useState(DEFAULT_HOSTNAME);
  const [submitState, setSubmitState] = useState<SubmitState>({ kind: 'idle' });

  const showForm = !isConfiguredOnServer || showRotateForm;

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
      setAuthKey('');
      setShowRotateForm(false);
      setSubmitState({
        kind: 'success',
        response,
        message: 'Tailscale Funnel enabled. Your public webhook endpoint will come online automatically in a moment.',
      });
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
        <span className="badge badge-info">Optional · Recommended</span>
        <div className="hero-badge hero-badge-info" aria-hidden="true" style={{ marginTop: '12px' }}>
          {FUNNEL_HERO_ICON}
        </div>
        <h1 id="step-funnel-heading" className="screen-title">
          Public Webhooks
        </h1>
        <p className="screen-subtitle">
          Tailscale Funnel gives your assistant a secure public HTTPS address for incoming webhooks — without ever
          exposing this setup wizard or your private dashboards.
        </p>
      </div>

      <div className="funnel-compare-grid">
        <div className="funnel-compare-card">
          <h2 className="funnel-compare-title">Works without Funnel</h2>
          <ul className="funnel-compare-list">
            <li>Discord chat, threads, and scheduled reminders</li>
            <li>AI conversations and background tasks</li>
            <li>Automatic configuration and update syncing</li>
            <li>Private web dashboards on your local network or SSH tunnel</li>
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

      {isFirstBoot && !isConfiguredOnServer ? (
        <StatusBanner
          variant="info"
          message="Secret storage may still be initializing during initial boot. You can skip this step now and enable Tailscale Funnel anytime once the cluster finishes booting."
        />
      ) : null}

      {isConfiguredOnServer && !showRotateForm ? (
        <div className="verified-strip" role="status">
          <div className="verified-strip-info">
            <span className="badge badge-ok">
              {CHECK_ICON}
              Configured
            </span>
            <span>Tailscale Funnel auth key is saved.</span>
          </div>
          <button
            type="button"
            className="btn btn-secondary btn-sm"
            onClick={() => {
              setSubmitState({ kind: 'idle' });
              setShowRotateForm(true);
            }}
          >
            Rotate Auth Key
          </button>
        </div>
      ) : null}

      {submitState.kind === 'error' ? (
        <StatusBanner variant="error" message={submitState.message} />
      ) : null}

      {submitState.kind === 'success' ? (
        <div className="form-surface">
          <StatusBanner variant="success" message={submitState.message} />
          {submitState.response.pr?.url ? (
            <div className="ready-status-bar">
              <span>
                <strong>Config Pull Request:</strong>{' '}
                <a href={submitState.response.pr.url} target="_blank" rel="noreferrer">
                  {submitState.response.pr.url}
                </a>
              </span>
            </div>
          ) : null}
        </div>
      ) : null}

      {showForm ? (
        <form className="form-surface" onSubmit={(e) => void handleSubmit(e)}>
          <div className="gh-step-card">
            <h2 className="gh-step-title">Set up Tailscale in 3 quick steps</h2>
            <p className="gh-step-sub">
              If signing in lands you on the <strong>Machines</strong> page, use the links or top navigation bar below.
            </p>
            <ol className="help-steps" style={{ margin: 0 }}>
              <li>
                <strong>Enable MagicDNS &amp; HTTPS:</strong> Open the{' '}
                <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noreferrer">
                  DNS
                </a>{' '}
                tab, ensure <strong>MagicDNS</strong> is on, then scroll to <strong>HTTPS Certificates</strong> and
                click <strong>Enable HTTPS</strong>. (
                <a
                  href="https://tailscale.com/docs/how-to/set-up-https-certificates"
                  target="_blank"
                  rel="noreferrer"
                >
                  HTTPS docs
                </a>
                )
              </li>
              <li>
                <strong>Allow Funnel in Access Controls:</strong> Open the{' '}
                <a href="https://login.tailscale.com/admin/acls/file" target="_blank" rel="noreferrer">
                  Access controls
                </a>{' '}
                tab and confirm your policy allows the <code>funnel</code> attribute under <code>nodeAttrs</code>{' '}
                (enabled by default on most new tailnets). (
                <a href="https://tailscale.com/docs/features/tailscale-funnel" target="_blank" rel="noreferrer">
                  Funnel docs
                </a>
                )
              </li>
              <li>
                <strong>Generate a Reusable Auth Key:</strong> Open{' '}
                <a href="https://login.tailscale.com/admin/settings/keys" target="_blank" rel="noreferrer">
                  Settings → Keys
                </a>{' '}
                (top-right <strong>Settings</strong>, then <strong>Keys</strong> in the left sidebar), click{' '}
                <strong>Generate auth key</strong>, turn <strong>Reusable</strong> on (and{' '}
                <strong>Pre-approved</strong> if your tailnet requires device approval), then copy the{' '}
                <code>tskey-auth-...</code> key and paste it below. (
                <a
                  href="https://tailscale.com/docs/features/access-control/auth-keys"
                  target="_blank"
                  rel="noreferrer"
                >
                  Auth keys docs
                </a>
                )
              </li>
            </ol>
          </div>

          <div className="field">
            <div className="field-label-row">
              <label className="form-label" htmlFor="tailscale-authkey">
                Tailscale Auth Key
              </label>
              {isConfiguredOnServer ? <span className="badge badge-ok">Configured</span> : null}
            </div>
            <input
              id="tailscale-authkey"
              type="password"
              className="form-input"
              value={authKey}
              onChange={(e) => setAuthKey(e.target.value)}
              placeholder="tskey-auth-..."
              autoComplete="off"
            />
          </div>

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
              onChange={(e) => setHostname(e.target.value)}
              placeholder={DEFAULT_HOSTNAME}
              autoComplete="off"
            />
          </div>

          <div className="screen-footer">
            <button type="button" className="btn btn-ghost" onClick={() => setStep(4)}>
              ← Back
            </button>
            <div className="footer-right">
              {showRotateForm && isConfiguredOnServer ? (
                <button
                  type="button"
                  className="btn btn-ghost"
                  onClick={() => {
                    setShowRotateForm(false);
                    setSubmitState({ kind: 'idle' });
                  }}
                >
                  Cancel
                </button>
              ) : (
                <button type="button" className="btn btn-secondary" onClick={handleSkip}>
                  Skip for now →
                </button>
              )}
              <button
                type="submit"
                className="btn btn-primary"
                disabled={submitState.kind === 'submitting'}
              >
                {submitState.kind === 'submitting' ? 'Enabling...' : 'Enable Tailscale Funnel'}
              </button>
            </div>
          </div>
        </form>
      ) : (
        <div className="screen-footer">
          <button type="button" className="btn btn-ghost" onClick={() => setStep(4)}>
            ← Back
          </button>
          <div className="footer-right">
            <button type="button" className="btn btn-primary" onClick={() => setStep(6)}>
              Continue →
            </button>
          </div>
        </div>
      )}
    </section>
  );
}
