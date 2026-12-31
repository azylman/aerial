import { Banner, Button, Icon, InlineCode, Link, Spinner } from '@aerial/ui';
import type { WebhookSyncViewState } from '../hooks/useWebhookSync';

export interface WebhookSyncStatusProps {
  state: WebhookSyncViewState;
  onRetry: () => void;
}

const SYNC_BANNER_CLASS = 'mt-2';

export function WebhookSyncStatus({ state, onRetry }: WebhookSyncStatusProps) {
  if (state.kind === 'idle') {
    return null;
  }

  if (state.kind === 'waiting_for_funnel') {
    return (
      <Banner
        tone="info"
        role="status"
        aria-live="polite"
        icon={<Spinner size="sm" />}
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            {state.funnelReady
              ? 'Tailscale Funnel is online — wiring GitHub App webhooks...'
              : (state.funnelStageMessage ??
                'Waiting for Tailscale Funnel to come online and wire GitHub webhooks...')}
          </p>
        </div>
      </Banner>
    );
  }

  if (state.kind === 'synced') {
    return (
      <Banner
        tone="ok"
        role="status"
        aria-live="polite"
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            GitHub webhooks wired to{' '}
            <span className="inline-block max-w-full min-w-0 break-words [overflow-wrap:anywhere]">
              <InlineCode>{state.webhookUrl}</InlineCode>
            </span>
          </p>
          {state.synapseSyncPending ? (
            <p className="m-0 text-xs text-ink-muted">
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
        role="status"
        aria-live="polite"
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            Webhook URL is set, but your GitHub App still needs <strong>Active</strong> webhooks and
            repository event notifications enabled once.
          </p>
          {state.settingsUrl ? (
            <p className="m-0 text-xs text-ink-muted">
              <Link href={state.settingsUrl} external className="inline-flex items-center gap-1">
                Open GitHub App webhook settings
                <Icon name="arrow-up-right" size={14} />
              </Link>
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
        role="status"
        aria-live="polite"
        className={SYNC_BANNER_CLASS}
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
        role="status"
        aria-live="polite"
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0">
            Tailscale Funnel hasn&apos;t reported a public hostname yet. Make sure{' '}
            <strong>MagicDNS</strong> and <strong>HTTPS Certificates</strong> are enabled in
            Tailscale admin, then check again.
          </p>
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" onClick={onRetry}>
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
        role="alert"
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <p className="m-0 min-w-0 text-danger">{state.message}</p>
          {state.code === 'invalid_auth_key' ? (
            <p className="m-0 text-xs text-ink-muted">
              <Link href="https://login.tailscale.com/admin/settings/keys" external className="inline-flex items-center gap-1">
                Open Tailscale Keys
                <Icon name="arrow-up-right" size={14} />
              </Link>
            </p>
          ) : state.code === 'funnel_not_enabled' ? (
            <p className="m-0 text-xs text-ink-muted">
              <Link href="https://login.tailscale.com/admin/dns" external className="inline-flex items-center gap-1">
                Open Tailscale DNS
                <Icon name="arrow-up-right" size={14} />
              </Link>
            </p>
          ) : state.code === 'funnel_policy_required' ? (
            <>
              <p className="m-0 text-xs text-ink-muted">
                {state.enableUrl &&
                state.enableUrl.startsWith('https://login.tailscale.com/f/funnel') ? (
                  <>
                    <Link href={state.enableUrl} external className="inline-flex items-center gap-1">
                      Enable Tailscale Funnel for this node
                      <Icon name="arrow-up-right" size={14} />
                    </Link>
                    {' · '}
                  </>
                ) : null}
                <Link href="https://login.tailscale.com/admin/acls/file" external className="inline-flex items-center gap-1">
                  Open Tailscale Access Controls
                  <Icon name="arrow-up-right" size={14} />
                </Link>
              </p>
              <p className="m-0 text-xs text-ink-muted">
                Approve Funnel for this device using the link above, or enable Funnel access in your
                Tailscale Access Controls.
              </p>
            </>
          ) : null}
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" onClick={onRetry}>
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
      role="alert"
      className={SYNC_BANNER_CLASS}
    >
      <div className="flex min-w-0 flex-col gap-1.5">
        <p className="m-0 min-w-0 text-danger">{state.message}</p>
        <div className="mt-0.5 flex flex-wrap gap-2">
          <Button variant="secondary" size="sm" onClick={onRetry}>
            Check again
          </Button>
        </div>
      </div>
    </Banner>
  );
}
