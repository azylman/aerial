import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import { mapWebhookResponseToState, useWebhookSync } from './useWebhookSync';

function makeClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
  return {
    getStatus: vi.fn(),
    verifyDiscord: vi.fn(),
    resolveDiscordChannel: vi.fn(),
    saveDiscordChannel: vi.fn(),
    listDiscordChannels: vi.fn(),
    createGitHubManifest: vi.fn(),
    getGitHubInstallations: vi.fn(),
    bootstrap: vi.fn(),
    saveIdentity: vi.fn(),
    listEngines: vi.fn(),
    saveEngineAuth: vi.fn(),
    saveEngineModel: vi.fn(),
    startCLILogin: vi.fn(),
    getCLILogin: vi.fn(),
    submitCLILoginCode: vi.fn(),
    cancelCLILogin: vi.fn(),
    listAddons: vi.fn(),
    prepullAddons: vi.fn().mockResolvedValue(undefined),
    configureAddon: vi.fn(),
    startGoogleAuth: vi.fn(),
    runTestTurn: vi.fn(),
    provisionClusterHeartbeat: vi.fn(),
    provisionMorningBrief: vi.fn(),
    provisionWeekAhead: vi.fn(),
    provisionProactiveRoutines: vi.fn(),
    getWebhookStatus: vi.fn(),
    syncWebhooks: vi.fn(),
    ...overrides,
  };
}

describe('mapWebhookResponseToState', () => {
  it('maps all backend statuses including fallback URLs', () => {
    expect(
      mapWebhookResponseToState({
        status: 'wired',
        funnel_ready: true,
        funnel_fqdn: 'edge.tail.ts.net',
        github_wired: true,
        github_events_configured: true,
      }),
    ).toEqual({
      kind: 'synced',
      webhookUrl: 'https://edge.tail.ts.net/webhooks/github',
      funnelFqdn: 'edge.tail.ts.net',
      synapseSyncPending: false,
    });

    expect(
      mapWebhookResponseToState({
        status: 'github_app_not_configured',
        funnel_ready: true,
        funnel_fqdn: 'edge.tail.ts.net',
        github_wired: false,
        github_events_configured: false,
      }),
    ).toEqual({
      kind: 'github_app_not_configured',
      funnelReady: true,
      funnelFqdn: 'edge.tail.ts.net',
    });

    expect(
      mapWebhookResponseToState({
        status: 'funnel_error',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
        funnel_error_code: 'invalid_auth_key',
        funnel_error: 'Auth key expired or revoked.',
      }),
    ).toEqual({
      kind: 'funnel_error',
      code: 'invalid_auth_key',
      message: 'Auth key expired or revoked.',
    });

    expect(
      mapWebhookResponseToState({
        status: 'funnel_error',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
        funnel_error_code: 'funnel_policy_required',
        funnel_error: 'Funnel is not enabled for this node.',
        funnel_enable_url: 'https://login.tailscale.com/f/funnel?node=nNode1234',
      }),
    ).toEqual({
      kind: 'funnel_error',
      code: 'funnel_policy_required',
      message: 'Funnel is not enabled for this node.',
      enableUrl: 'https://login.tailscale.com/f/funnel?node=nNode1234',
    });

    expect(
      mapWebhookResponseToState({
        status: 'funnel_error',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
      }),
    ).toEqual({
      kind: 'funnel_error',
      message: 'Tailscale Funnel failed to start.',
    });

    expect(
      mapWebhookResponseToState({
        status: 'waiting_for_funnel',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
        funnel_stage: 'provisioning_cert',
        funnel_stage_message: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
      }),
    ).toEqual({
      kind: 'waiting_for_funnel',
      funnelReady: false,
      funnelStage: 'provisioning_cert',
      funnelStageMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
    });
  });
});

describe('useWebhookSync', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  afterEach(() => {
    vi.useRealTimers();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('polls with stepped backoff (4s then 10s), pauses when hidden, and times out after 3m', async () => {
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'waiting_for_funnel',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
    });
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'waiting_for_funnel',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
    });
    const client = makeClient({ getWebhookStatus, syncWebhooks });

    const { result } = renderHook(() => useWebhookSync(client, true));
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({ kind: 'waiting_for_funnel', funnelReady: false });

    // Fast poll after 3s
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3_000);
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(1);

    // Pause when tab is hidden
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(65_000);
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(1);

    // Resume when visible -> triggers immediate sync and switches to 4s slow poll
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await Promise.resolve();
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(2);

    // Advance past 3m total -> transitions to timed_out
    await act(async () => {
      await vi.advanceTimersByTimeAsync(120_000);
    });
    expect(result.current.state).toEqual({ kind: 'timed_out' });
  });

  it('immediately syncs when getWebhookStatus reports funnel_ready=true and handles errors', async () => {
    const getWebhookStatus = vi
      .fn()
      .mockResolvedValueOnce({
        status: 'waiting_for_funnel',
        funnel_ready: true,
        github_wired: false,
        github_events_configured: false,
      })
      .mockRejectedValueOnce(new Error('network down'));
    const syncWebhooks = vi
      .fn()
      .mockRejectedValueOnce(new Error('sync failed'))
      .mockRejectedValueOnce(new DOMException('aborted', 'AbortError'));
    const client = makeClient({ getWebhookStatus, syncWebhooks });

    const { result, rerender } = renderHook(({ enabled }) => useWebhookSync(client, enabled), {
      initialProps: { enabled: true },
    });
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({ kind: 'error', message: 'sync failed' });

    // Disable resets to idle; re-enable runs GET which fails
    rerender({ enabled: false });
    expect(result.current.state).toEqual({ kind: 'idle' });
    rerender({ enabled: true });
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({ kind: 'error', message: 'network down' });

    // AbortError is ignored cleanly
    await act(async () => {
      result.current.triggerSync();
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({ kind: 'waiting_for_funnel', funnelReady: false });
  });

  it('handles visibilitychange when idle, timeout on resume, non-Error failures, and wired fallback', async () => {
    expect(
      mapWebhookResponseToState({
        status: 'wired',
        funnel_ready: true,
        github_wired: true,
        github_events_configured: true,
      }),
    ).toEqual({ kind: 'synced', webhookUrl: '', synapseSyncPending: false });

    const getWebhookStatus = vi
      .fn()
      .mockResolvedValueOnce({
        status: 'waiting_for_funnel',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
      })
      .mockRejectedValueOnce('plain-string-err');
    const syncWebhooks = vi.fn().mockRejectedValueOnce('sync-string-err');
    const client = makeClient({ getWebhookStatus, syncWebhooks });

    // Visibility change while disabled/idle is a no-op
    const { result, rerender } = renderHook(({ enabled }) => useWebhookSync(client, enabled), {
      initialProps: { enabled: false },
    });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(result.current.state).toEqual({ kind: 'idle' });

    // Enable -> waiting_for_funnel -> hide -> advance > 3m -> show -> timed_out
    rerender({ enabled: true });
    await act(async () => {
      await Promise.resolve();
    });
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190_000);
    });
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(result.current.state).toEqual({ kind: 'timed_out' });

    // Non-Error rejection in triggerSync
    await act(async () => {
      result.current.triggerSync();
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({
      kind: 'error',
      message: 'Unable to check webhook sync status.',
    });

    // Non-Error rejection in getWebhookStatus
    rerender({ enabled: false });
    rerender({ enabled: true });
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({
      kind: 'error',
      message: 'Unable to check webhook status.',
    });
  });

  it('stops scheduling polls if tab hides mid-sync and settles cleanly when wired', async () => {
    const syncWebhooks = vi
      .fn()
      .mockResolvedValueOnce({
        status: 'waiting_for_funnel',
        funnel_ready: false,
        github_wired: false,
        github_events_configured: false,
      })
      .mockResolvedValueOnce({
        status: 'wired',
        funnel_ready: true,
        webhook_url: 'https://edge.tail.ts.net/webhooks/github',
        github_wired: true,
        github_events_configured: true,
      });
    const client = makeClient({ syncWebhooks });

    const { result } = renderHook(() => useWebhookSync(client, false));
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    await act(async () => {
      result.current.triggerSync();
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({ kind: 'waiting_for_funnel', funnelReady: false });

    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await Promise.resolve();
    });

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await Promise.resolve();
    });
    expect(result.current.state).toEqual({
      kind: 'synced',
      webhookUrl: 'https://edge.tail.ts.net/webhooks/github',
      synapseSyncPending: false,
    });
  });

  it('stops polling immediately when funnel_error is returned', async () => {
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'funnel_error',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
      funnel_error_code: 'funnel_not_enabled',
      funnel_error: 'Funnel is not enabled on this tailnet.',
    });
    const client = makeClient({ syncWebhooks });

    const { result } = renderHook(() => useWebhookSync(client, false));
    await act(async () => {
      result.current.triggerSync();
      await Promise.resolve();
    });

    expect(result.current.state).toEqual({
      kind: 'funnel_error',
      code: 'funnel_not_enabled',
      message: 'Funnel is not enabled on this tailnet.',
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(20_000);
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(1);
  });

  it('syncs non-empty funnel_fqdn into wizardStore from getWebhookStatus and syncWebhooks', async () => {
    useWizardStore.setState({ status: { mode: 'day2' } });
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'from-get.tail123.ts.net',
      github_wired: true,
      github_events_configured: true,
    });
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'from-sync.tail123.ts.net',
      github_wired: true,
      github_events_configured: true,
    });
    const client = makeClient({ getWebhookStatus, syncWebhooks });

    const { result } = renderHook(() => useWebhookSync(client, true));
    await act(async () => {
      await Promise.resolve();
    });
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('from-get.tail123.ts.net');

    await act(async () => {
      result.current.triggerSync();
      await Promise.resolve();
    });
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('from-sync.tail123.ts.net');
  });
});
