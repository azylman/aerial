import { Banner, Button, Icon, InlineCode, Link, Spinner, Text } from '@aerial/ui';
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
          <Text className="min-w-0">
            {state.funnelReady
              ? 'Tailscale Funnel is online — wiring GitHub App webhooks…'
              : (state.funnelStageMessage ??
                'Waiting for Tailscale Funnel to come online and wire GitHub webhooks…')}
          </Text>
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
          <Text className="min-w-0">
            GitHub webhooks wired to{' '}
            <span className="inline-block max-w-full min-w-0 break-words [overflow-wrap:anywhere]">
              <InlineCode>{state.webhookUrl}</InlineCode>
            </span>
          </Text>
          {state.synapseSyncPending ? (
            <Text size="xs" tone="muted">
              Deliveries will verify within ~1 minute.
            </Text>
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
          <Text className="min-w-0">
            Webhook URL is set, but your GitHub App still needs <strong>Active</strong> webhooks and
            repository event notifications enabled once.
          </Text>
          {state.settingsUrl ? (
            <Text size="xs" tone="muted">
              <Link href={state.settingsUrl} external className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-1 break-words">
                Open GitHub App webhook settings
                <Icon name="arrow-up-right" size={14} />
              </Link>
            </Text>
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
        <Text className="min-w-0">
          {state.funnelFqdn
            ? `Tailscale Funnel is online at ${state.funnelFqdn}. Connect your GitHub App to wire webhooks automatically.`
            : 'Tailscale Funnel is enabled. Connect your GitHub App to wire webhooks automatically.'}
        </Text>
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
          <Text className="min-w-0">
            Tailscale Funnel hasn&apos;t reported a public hostname yet. Make sure{' '}
            <strong>MagicDNS</strong> and <strong>HTTPS Certificates</strong> are enabled in
            Tailscale admin, then check again.
          </Text>
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" touchTarget onClick={onRetry}>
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
        className={SYNC_BANNER_CLASS}
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <Text tone="danger" className="min-w-0 break-words">{state.message}</Text>
          {state.code === 'invalid_auth_key' ? (
            <Text size="xs" tone="muted">
              <Link href="https://login.tailscale.com/admin/settings/keys" external className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-1 break-words">
                Open Tailscale Keys
                <Icon name="arrow-up-right" size={14} />
              </Link>
            </Text>
          ) : state.code === 'funnel_not_enabled' ? (
            <Text size="xs" tone="muted">
              <Link href="https://login.tailscale.com/admin/dns" external className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-1 break-words">
                Open Tailscale DNS
                <Icon name="arrow-up-right" size={14} />
              </Link>
            </Text>
          ) : state.code === 'funnel_policy_required' ? (
            <>
              <Text size="xs" tone="muted">
                {state.enableUrl &&
                state.enableUrl.startsWith('https://login.tailscale.com/f/funnel') ? (
                  <>
                    <Link href={state.enableUrl} external className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-1 break-words">
                      Enable Tailscale Funnel for this node
                      <Icon name="arrow-up-right" size={14} />
                    </Link>
                    {', '}
                  </>
                ) : null}
                <Link href="https://login.tailscale.com/admin/acls/file" external className="inline-flex max-w-full min-w-0 flex-wrap items-center gap-1 break-words">
                  Open Tailscale Access Controls
                  <Icon name="arrow-up-right" size={14} />
                </Link>
              </Text>
              <Text size="xs" tone="muted">
                Approve Funnel for this device using the link above, or enable Funnel access in your
                Tailscale Access Controls.
              </Text>
            </>
          ) : null}
          <div className="mt-0.5 flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" touchTarget onClick={onRetry}>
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
      className={SYNC_BANNER_CLASS}
    >
      <div className="flex min-w-0 flex-col gap-1.5">
        <Text tone="danger" className="min-w-0 break-words">{state.message}</Text>
        <div className="mt-0.5 flex flex-wrap gap-2">
          <Button variant="secondary" size="sm" touchTarget onClick={onRetry}>
            Check again
          </Button>
        </div>
      </div>
    </Banner>
  );
}
