import type { WebhookSyncViewState } from '../hooks/useWebhookSync';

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

export interface WebhookSyncStatusProps {
  state: WebhookSyncViewState;
  onRetry: () => void;
}

export function WebhookSyncStatus({ state, onRetry }: WebhookSyncStatusProps) {
  if (state.kind === 'idle') {
    return null;
  }

  if (state.kind === 'waiting_for_funnel') {
    return (
      <div className="webhook-sync-box webhook-sync-waiting" role="status" aria-live="polite">
        <span className="webhook-sync-spinner" aria-hidden="true" />
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">
            {state.funnelReady
              ? 'Tailscale Funnel is online — wiring GitHub App webhooks...'
              : (state.funnelStageMessage ??
                'Waiting for Tailscale Funnel to come online and wire GitHub webhooks...')}
          </p>
        </div>
      </div>
    );
  }

  if (state.kind === 'synced') {
    return (
      <div className="webhook-sync-box webhook-sync-ok" role="status" aria-live="polite">
        <span className="webhook-sync-icon" aria-hidden="true">
          {CHECK_ICON}
        </span>
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">
            GitHub webhooks wired to{' '}
            <code className="webhook-sync-url">{state.webhookUrl}</code>
          </p>
          {state.synapseSyncPending ? (
            <p className="webhook-sync-note">Deliveries will verify within ~1 minute.</p>
          ) : null}
        </div>
      </div>
    );
  }

  if (state.kind === 'needs_events') {
    return (
      <div className="webhook-sync-box webhook-sync-warn" role="status" aria-live="polite">
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">
            Webhook URL is set, but your GitHub App still needs <strong>Active</strong> webhooks and the 5
            required events (<code>push</code>, <code>pull_request</code>, <code>pull_request_review</code>,{' '}
            <code>check_run</code>, <code>workflow_run</code>) enabled once.
          </p>
          {state.settingsUrl ? (
            <p className="webhook-sync-note">
              <a href={state.settingsUrl} target="_blank" rel="noreferrer">
                Open GitHub App webhook settings ↗
              </a>
            </p>
          ) : null}
        </div>
      </div>
    );
  }

  if (state.kind === 'github_app_not_configured') {
    return (
      <div className="webhook-sync-box webhook-sync-info" role="status" aria-live="polite">
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">
            {state.funnelFqdn
              ? `Tailscale Funnel is online at ${state.funnelFqdn}. Connect your GitHub App to wire webhooks automatically.`
              : 'Tailscale Funnel is enabled. Connect your GitHub App to wire webhooks automatically.'}
          </p>
        </div>
      </div>
    );
  }

  if (state.kind === 'timed_out') {
    return (
      <div className="webhook-sync-box webhook-sync-warn" role="status" aria-live="polite">
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">
            Tailscale Funnel hasn&apos;t reported a public hostname yet. Make sure <strong>MagicDNS</strong> and{' '}
            <strong>HTTPS Certificates</strong> are enabled in Tailscale admin, then check again.
          </p>
          <div className="webhook-sync-actions">
            <button type="button" className="btn btn-secondary btn-sm" onClick={onRetry}>
              Check again
            </button>
          </div>
        </div>
      </div>
    );
  }

  if (state.kind === 'funnel_error') {
    return (
      <div className="webhook-sync-box webhook-sync-error" role="alert">
        <div className="webhook-sync-body">
          <p className="webhook-sync-text">{state.message}</p>
          {state.code === 'invalid_auth_key' ? (
            <p className="webhook-sync-note">
              <a href="https://login.tailscale.com/admin/settings/keys" target="_blank" rel="noreferrer">
                Open Tailscale Keys ↗
              </a>
            </p>
          ) : state.code === 'funnel_not_enabled' ? (
            <p className="webhook-sync-note">
              <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noreferrer">
                Open Tailscale DNS ↗
              </a>
            </p>
          ) : state.code === 'funnel_policy_required' ? (
            <>
              <p className="webhook-sync-note">
                {state.enableUrl && state.enableUrl.startsWith('https://login.tailscale.com/f/funnel') ? (
                  <>
                    <a href={state.enableUrl} target="_blank" rel="noreferrer">
                      Enable Tailscale Funnel for this node ↗
                    </a>
                    {' · '}
                  </>
                ) : null}
                <a href="https://login.tailscale.com/admin/acls/file" target="_blank" rel="noreferrer">
                  Open Tailscale Access Controls (JSON) ↗
                </a>
              </p>
              <p className="webhook-sync-note">
                In the JSON editor, add{' '}
                <code>{`"nodeAttrs": [{"target": ["autogroup:member"], "attr": ["funnel"]}]`}</code> and save.
              </p>
            </>
          ) : null}
          <div className="webhook-sync-actions">
            <button type="button" className="btn btn-secondary btn-sm" onClick={onRetry}>
              Check again
            </button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="webhook-sync-box webhook-sync-error" role="alert">
      <div className="webhook-sync-body">
        <p className="webhook-sync-text">{state.message}</p>
        <div className="webhook-sync-actions">
          <button type="button" className="btn btn-secondary btn-sm" onClick={onRetry}>
            Check again
          </button>
        </div>
      </div>
    </div>
  );
}
