import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { WebhookSyncStatus } from './WebhookSyncStatus';

describe('WebhookSyncStatus', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders nothing for idle state', () => {
    const { container } = render(
      <WebhookSyncStatus state={{ kind: 'idle' }} onRetry={vi.fn()} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders waiting_for_funnel both before and after Funnel is ready', () => {
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'waiting_for_funnel', funnelReady: false }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText(/Waiting for Tailscale Funnel to come online/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus
        state={{
          kind: 'waiting_for_funnel',
          funnelReady: false,
          funnelStage: 'provisioning_cert',
          funnelStageMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
        }}
        onRetry={vi.fn()}
      />,
    );
    expect(
      screen.getByText("Provisioning Let's Encrypt TLS certificate (usually ~30–60s)..."),
    ).toBeTruthy();

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'waiting_for_funnel', funnelReady: true }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText(/Tailscale Funnel is online — wiring GitHub App webhooks/)).toBeTruthy();
  });

  it('renders synced state with and without synapseSyncPending', () => {
    const { rerender } = render(
      <WebhookSyncStatus
        state={{
          kind: 'synced',
          webhookUrl: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
          synapseSyncPending: false,
        }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText('https://aerial-edge.tail1234.ts.net/webhooks/github')).toBeTruthy();
    expect(screen.queryByText(/Deliveries will verify/)).toBeNull();

    rerender(
      <WebhookSyncStatus
        state={{
          kind: 'synced',
          webhookUrl: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
          synapseSyncPending: true,
        }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText('Deliveries will verify within ~1 minute.')).toBeTruthy();
  });

  it('renders needs_events with and without settingsUrl', () => {
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'needs_events', synapseSyncPending: false }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText(/Webhook URL is set/)).toBeTruthy();
    expect(screen.queryByRole('link')).toBeNull();

    rerender(
      <WebhookSyncStatus
        state={{
          kind: 'needs_events',
          settingsUrl: 'https://github.com/settings/apps/aerial',
          synapseSyncPending: false,
        }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByRole('link', { name: /Open GitHub App webhook settings/ }).getAttribute('href')).toBe(
      'https://github.com/settings/apps/aerial',
    );
  });

  it('renders github_app_not_configured, timed_out, and error states with actions', () => {
    const onRetry = vi.fn();
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'github_app_not_configured', funnelReady: true, funnelFqdn: 'aerial.tail1.ts.net' }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByText(/Tailscale Funnel is online at aerial.tail1.ts.net/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'github_app_not_configured', funnelReady: false }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByText(/Tailscale Funnel is enabled/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus state={{ kind: 'timed_out' }} onRetry={onRetry} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'error', message: 'Backend unreachable' }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Backend unreachable');
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    expect(onRetry).toHaveBeenCalledTimes(2);
  });

  it('renders funnel_error with Tailscale admin links and retry action', () => {
    const onRetry = vi.fn();
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'funnel_error', code: 'invalid_auth_key', message: 'Invalid Tailscale auth key.' }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Invalid Tailscale auth key.');
    expect(screen.getByRole('link', { name: /Open Tailscale Keys/ }).getAttribute('href')).toBe(
      'https://login.tailscale.com/admin/settings/keys',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'funnel_error', code: 'funnel_not_enabled', message: 'Enable Funnel in DNS.' }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Enable Funnel in DNS.');
    expect(screen.getByRole('link', { name: /Open Tailscale DNS/ }).getAttribute('href')).toBe(
      'https://login.tailscale.com/admin/dns',
    );

    rerender(
      <WebhookSyncStatus
        state={{
          kind: 'funnel_error',
          code: 'funnel_policy_required',
          message: 'Funnel is not enabled for this node.',
          enableUrl: 'https://login.tailscale.com/f/funnel?node=nNode1234',
        }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Tailscale Access Controls');
    expect(screen.getByRole('link', { name: /Enable Tailscale Funnel for this node/ }).getAttribute('href')).toBe(
      'https://login.tailscale.com/f/funnel?node=nNode1234',
    );
    expect(screen.getByRole('link', { name: /Open Tailscale Access Controls/ }).getAttribute('href')).toBe(
      'https://login.tailscale.com/admin/acls/file',
    );

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'funnel_error', code: 'pod_error', message: 'Pod CrashLoopBackOff.' }}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Pod CrashLoopBackOff.');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('preserves rendered status content across unchanged rerenders for all states', () => {
    const onRetry = vi.fn();
    const cases = [
      { state: { kind: 'waiting_for_funnel' as const, funnelReady: false }, expected: 'Waiting for Tailscale Funnel' },
      { state: { kind: 'synced' as const, webhookUrl: 'https://a.ts.net/webhooks/github', synapseSyncPending: true }, expected: 'https://a.ts.net/webhooks/github' },
      { state: { kind: 'needs_events' as const, settingsUrl: 'https://github.com/settings/apps/a', synapseSyncPending: false }, expected: 'Open GitHub App webhook settings' },
      { state: { kind: 'github_app_not_configured' as const, funnelReady: true, funnelFqdn: 'a.ts.net' }, expected: 'a.ts.net' },
      { state: { kind: 'timed_out' as const }, expected: 'MagicDNS' },
      { state: { kind: 'funnel_error' as const, code: 'invalid_auth_key', message: 'bad key' }, expected: 'bad key' },
      { state: { kind: 'error' as const, message: 'err' }, expected: 'err' },
    ];
    for (const { state, expected } of cases) {
      const { container, rerender, unmount } = render(
        <WebhookSyncStatus state={state} onRetry={onRetry} />,
      );
      expect(container.textContent).toContain(expected);
      rerender(<WebhookSyncStatus state={state} onRetry={onRetry} />);
      expect(container.textContent).toContain(expected);
      unmount();
    }
  });
});
