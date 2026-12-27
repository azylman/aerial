import { Banner, Button } from '@aerial/ui';
import type { WebhookSyncViewState } from '../hooks/useWebhookSync';

export interface WebhookSyncStatusProps {
  state: WebhookSyncViewState;
  onRetry: () => void;
}

const SYNC_BANNER_CLASS = 'mt-2 border-0 border-l-[3.5px] rounded-xl text-[0.82rem] leading-[1.45]';

export function WebhookSyncStatus({ state, onRetry }: WebhookSyncStatusProps) {
  if (state.kind === 'idle') {
    return null;
  }

  if (state.kind === 'waiting_for_funnel') {
    return (
      <div
        className="mt-2 flex items-start gap-2.5 rounded-xl border-0 border-l-[3.5px] border-l-info bg-info/10 px-3.5 py-2.5 text-[0.82rem] leading-[1.45] text-ink"
        role="status"
        aria-live="polite"
      >
        <span
          className="mt-0.5 size-3.5 shrink-0 animate-spin rounded-full border-2 border-accent/25 border-t-accent motion-reduce:animate-none"
          aria-hidden="true"
        />
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <p className="m-0 min-w-0">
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
      <Banner
        tone="ok"
        size="sm"
        role="status"
        aria-live="polite"
        className={`${SYNC_BANNER_CLASS} border-l-ok`}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            GitHub webhooks wired to{' '}
            <code className="inline-block max-w-full min-w-0 break-words text-ink [overflow-wrap:anywhere]">
              {state.webhookUrl}
            </code>
          </p>
          {state.synapseSyncPending ? (
            <p className="m-0 text-[0.78rem] text-ink-muted">
              Deliveries will verify within ~1 minute.
            </p>
          ) : null}
        </div>
      </Banner>
    );
  }

  if (state.kind === 'needs_events') {
    return (
      <Banner
        tone="warn"
        size="sm"
        role="status"
        aria-live="polite"
        className={`${SYNC_BANNER_CLASS} border-l-warn`}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            Webhook URL is set, but your GitHub App still needs <strong>Active</strong> webhooks and
            repository event notifications enabled once.
          </p>
          {state.settingsUrl ? (
            <p className="m-0 text-[0.78rem] text-ink-muted">
              <a href={state.settingsUrl} target="_blank" rel="noreferrer">
                Open GitHub App webhook settings ↗
              </a>
            </p>
          ) : null}
        </div>
      </Banner>
    );
  }

  if (state.kind === 'github_app_not_configured') {
    return (
      <Banner
        tone="info"
        size="sm"
        role="status"
        aria-live="polite"
        className={`${SYNC_BANNER_CLASS} border-l-info`}
      >
        <p className="m-0 min-w-0">
          {state.funnelFqdn
            ? `Tailscale Funnel is online at ${state.funnelFqdn}. Connect your GitHub App to wire webhooks automatically.`
            : 'Tailscale Funnel is enabled. Connect your GitHub App to wire webhooks automatically.'}
        </p>
      </Banner>
    );
  }

  if (state.kind === 'timed_out') {
    return (
      <Banner
        tone="warn"
        size="sm"
        role="status"
        aria-live="polite"
        className={`${SYNC_BANNER_CLASS} border-l-warn`}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            Tailscale Funnel hasn&apos;t reported a public hostname yet. Make sure{' '}
            <strong>MagicDNS</strong> and <strong>HTTPS Certificates</strong> are enabled in
            Tailscale admin, then check again.
          </p>
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" className="rounded-full" onClick={onRetry}>
              Check again
            </Button>
          </div>
        </div>
      </Banner>
    );
  }

  if (state.kind === 'funnel_error') {
    return (
      <Banner
        tone="danger"
        size="sm"
        role="alert"
        className={`${SYNC_BANNER_CLASS} border-l-danger`}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0 text-danger">{state.message}</p>
          {state.code === 'invalid_auth_key' ? (
            <p className="m-0 text-[0.78rem] text-ink-muted">
              <a
                href="https://login.tailscale.com/admin/settings/keys"
                target="_blank"
                rel="noreferrer"
              >
                Open Tailscale Keys ↗
              </a>
            </p>
          ) : state.code === 'funnel_not_enabled' ? (
            <p className="m-0 text-[0.78rem] text-ink-muted">
              <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noreferrer">
                Open Tailscale DNS ↗
              </a>
            </p>
          ) : state.code === 'funnel_policy_required' ? (
            <>
              <p className="m-0 text-[0.78rem] text-ink-muted">
                {state.enableUrl &&
                state.enableUrl.startsWith('https://login.tailscale.com/f/funnel') ? (
                  <>
                    <a href={state.enableUrl} target="_blank" rel="noreferrer">
                      Enable Tailscale Funnel for this node ↗
                    </a>
                    {' · '}
                  </>
                ) : null}
                <a
                  href="https://login.tailscale.com/admin/acls/file"
                  target="_blank"
                  rel="noreferrer"
                >
                  Open Tailscale Access Controls ↗
                </a>
              </p>
              <p className="m-0 text-[0.78rem] text-ink-muted">
                Approve Funnel for this device using the link above, or enable Funnel access in your
                Tailscale Access Controls.
              </p>
            </>
          ) : null}
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" className="rounded-full" onClick={onRetry}>
              Check again
            </Button>
          </div>
        </div>
      </Banner>
    );
  }

  return (
    <Banner
      tone="danger"
      size="sm"
      role="alert"
      className={`${SYNC_BANNER_CLASS} border-l-danger`}
    >
      <div className="flex min-w-0 flex-col gap-1.5">
        <p className="m-0 min-w-0 text-danger">{state.message}</p>
        <div className="mt-0.5 flex flex-wrap gap-2">
          <Button variant="secondary" size="sm" className="rounded-full" onClick={onRetry}>
            Check again
          </Button>
        </div>
      </div>
    </Banner>
  );
}
