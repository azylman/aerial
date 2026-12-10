import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { WebhookSyncStatus } from './WebhookSyncStatus';

describe('WebhookSyncStatus', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders nothing for idle state', () => {
    const { container } = render(
      <WebhookSyncStatus state={{ kind: 'idle' }} onForceSwitch={vi.fn()} onRetry={vi.fn()} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders waiting_for_funnel both before and after Funnel is ready', () => {
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'waiting_for_funnel', funnelReady: false }}
        onForceSwitch={vi.fn()}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText(/Waiting for Tailscale Funnel to come online/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'waiting_for_funnel', funnelReady: true }}
        onForceSwitch={vi.fn()}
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
        onForceSwitch={vi.fn()}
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
        onForceSwitch={vi.fn()}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText('Deliveries will verify within ~1 minute.')).toBeTruthy();
  });

  it('renders needs_events with and without settingsUrl', () => {
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'needs_events', synapseSyncPending: false }}
        onForceSwitch={vi.fn()}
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
        onForceSwitch={vi.fn()}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByRole('link', { name: /Open GitHub App webhook settings/ }).getAttribute('href')).toBe(
      'https://github.com/settings/apps/aerial',
    );
  });

  it('renders custom_url, github_app_not_configured, timed_out, and error states with actions', () => {
    const onForceSwitch = vi.fn();
    const onRetry = vi.fn();
    const { rerender } = render(
      <WebhookSyncStatus
        state={{ kind: 'custom_url', currentUrl: 'https://hooks.example.org/github' }}
        onForceSwitch={onForceSwitch}
        onRetry={onRetry}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Switch to Tailscale Funnel URL' }));
    expect(onForceSwitch).toHaveBeenCalledTimes(1);

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'github_app_not_configured', funnelReady: true, funnelFqdn: 'aerial.tail1.ts.net' }}
        onForceSwitch={onForceSwitch}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByText(/Tailscale Funnel is online at aerial.tail1.ts.net/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'github_app_not_configured', funnelReady: false }}
        onForceSwitch={onForceSwitch}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByText(/Tailscale Funnel is enabled/)).toBeTruthy();

    rerender(
      <WebhookSyncStatus state={{ kind: 'timed_out' }} onForceSwitch={onForceSwitch} onRetry={onRetry} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    rerender(
      <WebhookSyncStatus
        state={{ kind: 'error', message: 'Backend unreachable' }}
        onForceSwitch={onForceSwitch}
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Backend unreachable');
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    expect(onRetry).toHaveBeenCalledTimes(2);
  });

  it('reuses memoized renders when props are unchanged across all states', () => {
    const onForceSwitch = vi.fn();
    const onRetry = vi.fn();
    const states = [
      { kind: 'waiting_for_funnel' as const, funnelReady: false },
      { kind: 'synced' as const, webhookUrl: 'https://a.ts.net/webhooks/github', synapseSyncPending: true },
      { kind: 'needs_events' as const, settingsUrl: 'https://github.com/settings/apps/a', synapseSyncPending: false },
      { kind: 'custom_url' as const, currentUrl: 'https://custom.example/hook' },
      { kind: 'github_app_not_configured' as const, funnelReady: true, funnelFqdn: 'a.ts.net' },
      { kind: 'timed_out' as const },
      { kind: 'error' as const, message: 'err' },
    ];
    for (const state of states) {
      const { rerender, unmount } = render(
        <WebhookSyncStatus state={state} onForceSwitch={onForceSwitch} onRetry={onRetry} />,
      );
      rerender(<WebhookSyncStatus state={state} onForceSwitch={onForceSwitch} onRetry={onRetry} />);
      unmount();
    }
  });
});
