import { useState, type FormEvent } from 'react';
import type { ConfigureAddonRequest, ConfigureAddonResponse, SocialAccountInput } from '../api/schemas';
import { StatusBanner } from '../components/StatusBanner';
import { useWizardStore } from '../store/wizardStore';
import './addon-ready-steps.css';

interface BlueskyAccountDraft {
  id: number;
  alias: string;
  handle: string;
  appPassword: string;
  requireApproval: boolean;
  watchEvents: boolean;
  channelId: string;
}

interface XAccountDraft {
  id: number;
  alias: string;
  scopes: string;
  watchEvents: boolean;
  channelId: string;
}

type SubmitState =
  | { kind: 'idle' }
  | { kind: 'submitting' }
  | { kind: 'success'; response: ConfigureAddonResponse; message: string }
  | { kind: 'error'; message: string };

const ADDON_TITLES: Readonly<Record<string, string>> = {
  google: 'Google Workspace',
  bluesky: 'Bluesky',
  x: 'X (Twitter)',
  homeassistant: 'Home Assistant',
  cloudflare: 'Cloudflare',
};

function toEnvSegment(alias: string): string {
  return alias
    .trim()
    .toUpperCase()
    .replace(/[^A-Z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '');
}

function setIfNonEmpty(target: Record<string, string>, key: string, value: string): void {
  const trimmed = value.trim();
  if (trimmed) target[key] = trimmed;
}

function validateBlueskyAliases(accounts: BlueskyAccountDraft[]): string | null {
  const seen = new Set<string>();
  for (const acct of accounts) {
    const alias = acct.alias.trim();
    if (!alias) continue;
    const seg = toEnvSegment(alias);
    if (!seg) {
      return `Bluesky alias "${alias}" must include at least one letter or number.`;
    }
    if (seen.has(seg)) {
      return `Bluesky aliases normalize to duplicate secret key segment "${seg}". Use distinct aliases.`;
    }
    seen.add(seg);
  }
  return null;
}

function getDefaultTimezone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'America/Los_Angeles';
}

export default function AddonConfigStep() {
  const apiClient = useWizardStore((s) => s.apiClient);
  const status = useWizardStore((s) => s.status);
  const selectedAddons = useWizardStore((s) => s.selectedAddons);
  const setStep = useWizardStore((s) => s.setStep);

  const [queueIndex, setQueueIndex] = useState(0);
  const [submitState, setSubmitState] = useState<SubmitState>({ kind: 'idle' });

  // Google fields
  const [googleClientId, setGoogleClientId] = useState('');
  const [googleClientSecret, setGoogleClientSecret] = useState('');
  const [primaryEmail, setPrimaryEmail] = useState('');
  const [assistantEmail, setAssistantEmail] = useState('');
  const [googleChannelId, setGoogleChannelId] = useState('');
  const [googleTimezone, setGoogleTimezone] = useState(getDefaultTimezone);
  const [enableGmail, setEnableGmail] = useState(true);
  const [enableCalendar, setEnableCalendar] = useState(true);
  const [provisionHeartbeat, setProvisionHeartbeat] = useState(true);

  // Bluesky fields
  const [nextDraftId, setNextDraftId] = useState(2);
  const [bskyAccounts, setBskyAccounts] = useState<BlueskyAccountDraft[]>([
    { id: 1, alias: 'main', handle: '', appPassword: '', requireApproval: true, watchEvents: false, channelId: '' },
  ]);

  // X fields
  const [xClientId, setXClientId] = useState('');
  const [xClientSecret, setXClientSecret] = useState('');
  const [xCallbackBaseUrl, setXCallbackBaseUrl] = useState('');
  const [xAccounts, setXAccounts] = useState<XAccountDraft[]>([
    { id: 1, alias: 'main', scopes: 'tweet.read,users.read,offline.access', watchEvents: false, channelId: '' },
  ]);

  // Home Assistant fields
  const [haUrl, setHaUrl] = useState('');
  const [haToken, setHaToken] = useState('');

  // Cloudflare fields
  const [cfToken, setCfToken] = useState('');

  if (selectedAddons.length === 0) {
    return (
      <section className="wizard-card" aria-labelledby="step-addon-config-heading">
        <h1 id="step-addon-config-heading" className="wizard-heading">
          Configure Add-ons
        </h1>
        <p className="wizard-subtitle">No add-ons are currently queued for configuration.</p>
        <div className="btn-row">
          <button type="button" className="btn-secondary" onClick={() => setStep(5)}>
            Choose Add-ons
          </button>
          <button type="button" className="btn-primary" onClick={() => setStep(7)}>
            Continue to Finish →
          </button>
        </div>
      </section>
    );
  }

  const safeIndex = Math.min(queueIndex, selectedAddons.length - 1);
  const currentAddon = selectedAddons[safeIndex]!;
  const displayName = ADDON_TITLES[currentAddon] ?? currentAddon;
  const isLastInQueue = safeIndex >= selectedAddons.length - 1;

  function moveNext(): void {
    setSubmitState({ kind: 'idle' });
    if (isLastInQueue) {
      setStep(7);
    } else {
      setQueueIndex(safeIndex + 1);
    }
  }

  function buildRequest(): ConfigureAddonRequest {
    const req: ConfigureAddonRequest = {};
    if (currentAddon === 'google') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'GOOGLE_OAUTH_CLIENT_ID', googleClientId);
      setIfNonEmpty(secrets, 'GOOGLE_OAUTH_CLIENT_SECRET', googleClientSecret);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      if (primaryEmail.trim()) req.primary_email = primaryEmail.trim();
      if (assistantEmail.trim()) req.assistant_email = assistantEmail.trim();
      if (googleChannelId.trim()) req.channel_id = googleChannelId.trim();
      if (googleTimezone.trim()) req.timezone = googleTimezone.trim();
      req.enable_gmail = enableGmail;
      req.enable_calendar = enableCalendar;
      req.provision_heartbeat = provisionHeartbeat;
      return req;
    }

    if (currentAddon === 'bluesky') {
      const secrets: Record<string, string> = {};
      const accounts: SocialAccountInput[] = bskyAccounts
        .filter((a) => a.alias.trim() !== '')
        .map((a) => {
          const alias = a.alias.trim();
          const entry: SocialAccountInput = {
            alias,
            require_approval_on_writes: a.requireApproval,
            watch_events: a.watchEvents,
          };
          if (a.handle.trim()) entry.handle = a.handle.trim();
          if (a.channelId.trim()) entry.channel_id = a.channelId.trim();
          const envKey = toEnvSegment(alias);
          if (envKey) setIfNonEmpty(secrets, `BSKY_${envKey}_APP_PASSWORD`, a.appPassword);
          return entry;
        });
      req.accounts = accounts;
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      return req;
    }

    if (currentAddon === 'x') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'X_OAUTH_CLIENT_SECRET', xClientSecret);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      if (xClientId.trim()) req.client_id = xClientId.trim();
      if (xCallbackBaseUrl.trim()) req.callback_base_url = xCallbackBaseUrl.trim();
      req.accounts = xAccounts
        .filter((a) => a.alias.trim() !== '')
        .map((a) => {
          const scopes = a.scopes
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean);
          const entry: SocialAccountInput = {
            alias: a.alias.trim(),
            watch_events: a.watchEvents,
          };
          if (scopes.length > 0) entry.scopes = scopes;
          return entry;
        });
      return req;
    }

    if (currentAddon === 'homeassistant') {
      const secrets: Record<string, string> = {};
      setIfNonEmpty(secrets, 'HA_URL', haUrl);
      setIfNonEmpty(secrets, 'HA_TOKEN', haToken);
      if (Object.keys(secrets).length > 0) req.secrets = secrets;
      return req;
    }

    const secrets: Record<string, string> = {};
    setIfNonEmpty(secrets, 'CLOUDFLARE_MCP_TOKEN', cfToken);
    if (Object.keys(secrets).length > 0) req.secrets = secrets;
    return req;
  }

  async function handleSubmit(e: FormEvent): Promise<void> {
    e.preventDefault();
    if (currentAddon === 'bluesky') {
      const aliasError = validateBlueskyAliases(bskyAccounts);
      if (aliasError) {
        setSubmitState({ kind: 'error', message: aliasError });
        return;
      }
    }
    setSubmitState({ kind: 'submitting' });
    try {
      const response = await apiClient.configureAddon(currentAddon, buildRequest());
      setSubmitState({
        kind: 'success',
        response,
        message: `${displayName} configuration saved.`,
      });
    } catch (err: unknown) {
      setSubmitState({ kind: 'error', message: (err as Error).message });
    }
  }

  function addBskyAccount(): void {
    const id = nextDraftId;
    setNextDraftId(id + 1);
    setBskyAccounts((prev) => [
      ...prev,
      { id, alias: '', handle: '', appPassword: '', requireApproval: true, watchEvents: false, channelId: '' },
    ]);
  }

  function addXAccount(): void {
    const id = nextDraftId;
    setNextDraftId(id + 1);
    setXAccounts((prev) => [
      ...prev,
      { id, alias: '', scopes: 'tweet.read,users.read,offline.access', watchEvents: false, channelId: '' },
    ]);
  }

  return (
    <section className="wizard-card" aria-labelledby="step-addon-config-heading">
      <div className="queue-header">
        <div>
          <h1 id="step-addon-config-heading" className="wizard-heading">
            Configure {displayName}
          </h1>
          <p className="wizard-subtitle">
            Secrets are write-only and stored directly in your cluster secret store.
          </p>
        </div>
        <span className="queue-progress" aria-live="polite">
          App {safeIndex + 1} of {selectedAddons.length}
        </span>
      </div>

      {status?.oauth_status_error && (currentAddon === 'google' || currentAddon === 'x') ? (
        <div className="oauth-panel">
          OAuth status check note: {status.oauth_status_error}
        </div>
      ) : null}

      <form className="addon-form" onSubmit={(e) => void handleSubmit(e)}>
        {currentAddon === 'google' ? (
          <>
            <div className="form-grid">
              <div className="form-field">
                <label className="form-label" htmlFor="google-client-id">
                  Google OAuth Client ID
                </label>
                <input
                  id="google-client-id"
                  type="text"
                  className="form-input"
                  value={googleClientId}
                  onChange={(e) => setGoogleClientId(e.target.value)}
                  placeholder="123456.apps.googleusercontent.com"
                  autoComplete="off"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="google-client-secret">
                  Google OAuth Client Secret
                </label>
                <input
                  id="google-client-secret"
                  type="password"
                  className="form-input"
                  value={googleClientSecret}
                  onChange={(e) => setGoogleClientSecret(e.target.value)}
                  placeholder="Write-only secret"
                  autoComplete="off"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="google-primary-email">
                  Primary Email (optional)
                </label>
                <input
                  id="google-primary-email"
                  type="email"
                  className="form-input"
                  value={primaryEmail}
                  onChange={(e) => setPrimaryEmail(e.target.value)}
                  placeholder="you@example.com"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="google-assistant-email">
                  Assistant Email (optional)
                </label>
                <input
                  id="google-assistant-email"
                  type="email"
                  className="form-input"
                  value={assistantEmail}
                  onChange={(e) => setAssistantEmail(e.target.value)}
                  placeholder="assistant@example.com"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="google-channel-id">
                  Discord Channel ID (optional)
                </label>
                <input
                  id="google-channel-id"
                  type="text"
                  className="form-input"
                  value={googleChannelId}
                  onChange={(e) => setGoogleChannelId(e.target.value)}
                  placeholder="123456789012345678"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="google-timezone">
                  Timezone
                </label>
                <input
                  id="google-timezone"
                  type="text"
                  className="form-input"
                  value={googleTimezone}
                  onChange={(e) => setGoogleTimezone(e.target.value)}
                />
              </div>
            </div>
            <div className="checkbox-row">
              <label className="checkbox-label">
                <input type="checkbox" checked={enableGmail} onChange={(e) => setEnableGmail(e.target.checked)} />
                Enable Gmail
              </label>
              <label className="checkbox-label">
                <input type="checkbox" checked={enableCalendar} onChange={(e) => setEnableCalendar(e.target.checked)} />
                Enable Calendar
              </label>
              <label className="checkbox-label">
                <input
                  type="checkbox"
                  checked={provisionHeartbeat}
                  onChange={(e) => setProvisionHeartbeat(e.target.checked)}
                />
                Enable Inbox & Calendar Heartbeat
              </label>
            </div>
          </>
        ) : null}

        {currentAddon === 'bluesky' ? (
          <div className="account-list">
            {bskyAccounts.map((acct, idx) => (
              <div key={acct.id} className="account-card">
                <div className="account-card-header">
                  <span className="account-card-title">Bluesky Account {idx + 1}</span>
                  {bskyAccounts.length > 1 ? (
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={() => setBskyAccounts((prev) => prev.filter((item) => item.id !== acct.id))}
                    >
                      Remove
                    </button>
                  ) : null}
                </div>
                <div className="form-grid">
                  <div className="form-field">
                    <label className="form-label" htmlFor={`bsky-alias-${acct.id}`}>
                      Alias
                    </label>
                    <input
                      id={`bsky-alias-${acct.id}`}
                      type="text"
                      className="form-input"
                      value={acct.alias}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, alias: e.target.value } : item)),
                        )
                      }
                      placeholder="main"
                      required
                    />
                  </div>
                  <div className="form-field">
                    <label className="form-label" htmlFor={`bsky-handle-${acct.id}`}>
                      Handle
                    </label>
                    <input
                      id={`bsky-handle-${acct.id}`}
                      type="text"
                      className="form-input"
                      value={acct.handle}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, handle: e.target.value } : item)),
                        )
                      }
                      placeholder="name.bsky.social"
                      required
                    />
                  </div>
                  <div className="form-field">
                    <label className="form-label" htmlFor={`bsky-pw-${acct.id}`}>
                      App Password
                    </label>
                    <input
                      id={`bsky-pw-${acct.id}`}
                      type="password"
                      className="form-input"
                      value={acct.appPassword}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, appPassword: e.target.value } : item)),
                        )
                      }
                      placeholder="xxxx-xxxx-xxxx-xxxx"
                      autoComplete="off"
                    />
                  </div>
                  <div className="form-field">
                    <label className="form-label" htmlFor={`bsky-ch-${acct.id}`}>
                      Notification Channel ID (optional)
                    </label>
                    <input
                      id={`bsky-ch-${acct.id}`}
                      type="text"
                      className="form-input"
                      value={acct.channelId}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, channelId: e.target.value } : item)),
                        )
                      }
                      placeholder="123456789012345678"
                    />
                  </div>
                </div>
                <div className="checkbox-row">
                  <label className="checkbox-label">
                    <input
                      type="checkbox"
                      checked={acct.requireApproval}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, requireApproval: e.target.checked } : item)),
                        )
                      }
                    />
                    Require approval before posting
                  </label>
                  <label className="checkbox-label">
                    <input
                      type="checkbox"
                      checked={acct.watchEvents}
                      onChange={(e) =>
                        setBskyAccounts((prev) =>
                          prev.map((item) => (item.id === acct.id ? { ...item, watchEvents: e.target.checked } : item)),
                        )
                      }
                    />
                    Watch mentions
                  </label>
                </div>
              </div>
            ))}
            <div>
              <button type="button" className="btn-secondary" onClick={addBskyAccount}>
                + Add Bluesky Account
              </button>
            </div>
          </div>
        ) : null}

        {currentAddon === 'x' ? (
          <>
            <div className="form-grid">
              <div className="form-field">
                <label className="form-label" htmlFor="x-client-id">
                  X OAuth Client ID
                </label>
                <input
                  id="x-client-id"
                  type="text"
                  className="form-input"
                  value={xClientId}
                  onChange={(e) => setXClientId(e.target.value)}
                  placeholder="Client ID"
                  required
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="x-client-secret">
                  X OAuth Client Secret
                </label>
                <input
                  id="x-client-secret"
                  type="password"
                  className="form-input"
                  value={xClientSecret}
                  onChange={(e) => setXClientSecret(e.target.value)}
                  placeholder="Write-only secret"
                  autoComplete="off"
                />
              </div>
              <div className="form-field">
                <label className="form-label" htmlFor="x-callback-base">
                  HTTPS Callback Base URL
                </label>
                <input
                  id="x-callback-base"
                  type="url"
                  className="form-input"
                  value={xCallbackBaseUrl}
                  onChange={(e) => setXCallbackBaseUrl(e.target.value)}
                  placeholder="https://oauth.example.com"
                  required
                />
              </div>
            </div>
            <div className="account-list">
              {xAccounts.map((acct, idx) => (
                <div key={acct.id} className="account-card">
                  <div className="account-card-header">
                    <span className="account-card-title">X Account {idx + 1}</span>
                    {xAccounts.length > 1 ? (
                      <button
                        type="button"
                        className="btn-secondary"
                        onClick={() => setXAccounts((prev) => prev.filter((item) => item.id !== acct.id))}
                      >
                        Remove
                      </button>
                    ) : null}
                  </div>
                  <div className="form-grid">
                    <div className="form-field">
                      <label className="form-label" htmlFor={`x-alias-${acct.id}`}>
                        Alias
                      </label>
                      <input
                        id={`x-alias-${acct.id}`}
                        type="text"
                        className="form-input"
                        value={acct.alias}
                        onChange={(e) =>
                          setXAccounts((prev) =>
                            prev.map((item) => (item.id === acct.id ? { ...item, alias: e.target.value } : item)),
                          )
                        }
                        placeholder="main"
                        required
                      />
                    </div>
                    <div className="form-field">
                      <label className="form-label" htmlFor={`x-scopes-${acct.id}`}>
                        Scopes (comma-separated)
                      </label>
                      <input
                        id={`x-scopes-${acct.id}`}
                        type="text"
                        className="form-input"
                        value={acct.scopes}
                        onChange={(e) =>
                          setXAccounts((prev) =>
                            prev.map((item) => (item.id === acct.id ? { ...item, scopes: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                  </div>
                </div>
              ))}
              <div>
                <button type="button" className="btn-secondary" onClick={addXAccount}>
                  + Add X Account
                </button>
              </div>
            </div>
          </>
        ) : null}

        {currentAddon === 'homeassistant' ? (
          <div className="form-grid">
            <div className="form-field">
              <label className="form-label" htmlFor="ha-url">
                Home Assistant URL
              </label>
              <input
                id="ha-url"
                type="url"
                className="form-input"
                value={haUrl}
                onChange={(e) => setHaUrl(e.target.value)}
                placeholder="http://homeassistant.local:8123"
                required
              />
            </div>
            <div className="form-field">
              <label className="form-label" htmlFor="ha-token">
                Long-Lived Access Token
              </label>
              <input
                id="ha-token"
                type="password"
                className="form-input"
                value={haToken}
                onChange={(e) => setHaToken(e.target.value)}
                placeholder="Write-only token"
                autoComplete="off"
                required
              />
            </div>
          </div>
        ) : null}

        {currentAddon === 'cloudflare' ? (
          <div className="form-field">
            <label className="form-label" htmlFor="cf-token">
              Cloudflare API Token
            </label>
            <input
              id="cf-token"
              type="password"
              className="form-input"
              value={cfToken}
              onChange={(e) => setCfToken(e.target.value)}
              placeholder="Write-only token"
              autoComplete="off"
              required
            />
          </div>
        ) : null}

        {submitState.kind === 'error' ? (
          <StatusBanner variant="error" message={submitState.message} />
        ) : null}

        {submitState.kind === 'success' ? (
          <>
            <StatusBanner variant="success" message={submitState.message} />
            {submitState.response.callback_urls.length > 0 || submitState.response.pr?.url ? (
              <div className="result-meta">
                {submitState.response.callback_urls.length > 0 ? (
                  <div>
                    <strong>OAuth Callback URLs:</strong> {submitState.response.callback_urls.join(', ')}
                  </div>
                ) : null}
                {submitState.response.pr?.url ? (
                  <div>
                    <strong>Config Pull Request:</strong>{' '}
                    <a href={submitState.response.pr.url} target="_blank" rel="noreferrer">
                      {submitState.response.pr.url}
                    </a>
                  </div>
                ) : null}
              </div>
            ) : null}
          </>
        ) : null}

        <div className="step-footer">
          <button type="button" className="btn-secondary" onClick={() => setStep(5)}>
            Back to Add-ons
          </button>
          <div className="btn-row">
            <button type="button" className="btn-secondary" onClick={moveNext}>
              {isLastInQueue ? 'Skip to Finish' : 'Skip App'}
            </button>
            <button
              type="submit"
              className="btn-primary"
              disabled={submitState.kind === 'submitting'}
            >
              {submitState.kind === 'submitting' ? 'Saving...' : `Save ${displayName}`}
            </button>
            {submitState.kind === 'success' ? (
              <button type="button" className="btn-primary" onClick={moveNext}>
                {isLastInQueue ? 'Finish Setup →' : 'Next App →'}
              </button>
            ) : null}
          </div>
        </div>
      </form>
    </section>
  );
}
