import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import type { ClusterSummary } from '../api/schemas';
import { useWizardStore } from '../store/wizardStore';
import ReadyStep, { resolveConsoleHref } from './ReadyStep';

function makeCluster(allReady: boolean): ClusterSummary {
  return {
    all_ready: allReady,
    components: [
      {
        name: 'eri',
        namespace: 'default',
        present: true,
        ready: true,
        ready_replicas: 1,
        desired_replicas: 1,
      },
      {
        name: 'eri-restate',
        namespace: 'default',
        present: true,
        ready: allReady,
        ready_replicas: allReady ? 1 : 0,
        desired_replicas: 1,
      },
      {
        name: 'haro',
        namespace: 'default',
        present: true,
        ready: allReady,
        ready_replicas: allReady ? 1 : 0,
        desired_replicas: 1,
      },
      {
        name: 'restate-green',
        namespace: 'restate-green',
        present: true,
        ready: allReady,
        ready_replicas: allReady ? 1 : 0,
        desired_replicas: 1,
      },
    ],
  };
}

function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
  return {
    getStatus: vi.fn().mockResolvedValue({
      mode: 'day2',
      mode_info: { mode: 'day2', has_git_repository: true },
      cluster: makeCluster(true),
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
      },
      discord_channel: {
        id: '111222333444555666',
        name: 'suletta-dev',
        guild_id: '999888777666555444',
      },
    }),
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
    runTestTurn: vi.fn().mockResolvedValue({
      enqueued: true,
      status: 'queued',
      channel_id: '111222333444555666',
    }),
    provisionClusterHeartbeat: vi.fn().mockResolvedValue({
      cluster_heartbeat_status: 'provisioned',
    }),
    provisionMorningBrief: vi.fn().mockResolvedValue({
      status: 'created',
    }),
    provisionWeekAhead: vi.fn().mockResolvedValue({
      status: 'created',
    }),
    provisionProactiveRoutines: vi.fn().mockResolvedValue({
      status: 'created',
    }),
    getWebhookStatus: vi.fn(),
    syncWebhooks: vi.fn(),
    ...overrides,
  };
}

describe('ReadyStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      apiClient: makeMockClient(),
      status: null,
      assistantName: 'Nova',
      timezone: 'America/Los_Angeles',
      discordChannelId: '',
      discordChannelName: '',
      webhookProvider: null,
      currentStep: 8,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    cleanup();
  });

  it('refreshes status on mount, auto-activates intro and routines once, and renders zero-form handoff', async () => {
    const client = makeMockClient();
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Nova',
      discordChannelId: '111222333444555666',
      discordChannelName: '#suletta-dev',
    });

    const { container } = render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova is live!' })).toBeTruthy();
    expect(container.querySelector('form')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Start Onboarding Chat' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Enable Selected Routines' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Link Config Repo in Step 3' })).toBeNull();

    await waitFor(() => {
      expect(client.getStatus).toHaveBeenCalledTimes(1);
      expect(client.runTestTurn).toHaveBeenCalledTimes(1);
      expect(client.provisionClusterHeartbeat).toHaveBeenCalledTimes(1);
      expect(client.provisionMorningBrief).toHaveBeenCalledTimes(1);
      expect(client.provisionWeekAhead).toHaveBeenCalledTimes(1);
      expect(client.provisionProactiveRoutines).toHaveBeenCalledTimes(1);
    });

    expect(client.runTestTurn).toHaveBeenCalledWith('111222333444555666');
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledWith('111222333444555666', 'America/Los_Angeles');
    expect(client.provisionMorningBrief).toHaveBeenCalledWith('111222333444555666', 'America/Los_Angeles', 'Nova');
    expect(client.provisionWeekAhead).toHaveBeenCalledWith('111222333444555666', 'America/Los_Angeles');
    expect(client.provisionProactiveRoutines).toHaveBeenCalledWith('111222333444555666', 'America/Los_Angeles');

    await waitFor(() => {
      expect(screen.getByText('#suletta-dev · Intro sent')).toBeTruthy();
      expect(screen.getByText('Health alerts, briefs & proactive routines')).toBeTruthy();
    });

    expect(screen.getByText('All systems ready')).toBeTruthy();
    expect(screen.getByText('Synced with GitHub')).toBeTruthy();
    expect(screen.getByText('Optional · Not configured')).toBeTruthy();
    expect(
      screen.getByText(/You can customize Nova's personality and routines anytime—just ask directly in Discord\./),
    ).toBeTruthy();
    expect(container.querySelectorAll('[role="note"]')).toHaveLength(1);
    expect(screen.queryByText(/\(queued\)/)).toBeNull();
    expect(screen.queryByText(/\(accepted\)/)).toBeNull();

    const discordAppLink = screen.getByRole('link', { name: 'Open in Discord' });
    expect(discordAppLink.getAttribute('href')).toBe(
      'discord://discord.com/channels/999888777666555444/111222333444555666',
    );
    expect(discordAppLink.getAttribute('target')).toBeNull();

    const browserFallbackLink = screen.getByRole('link', { name: 'Open in browser' });
    expect(browserFallbackLink.getAttribute('href')).toBe(
      'https://discord.com/channels/999888777666555444/111222333444555666',
    );
    expect(browserFallbackLink.getAttribute('target')).toBe('_blank');
    expect(browserFallbackLink.getAttribute('rel')).toBe('noopener noreferrer');

    const consoleLink = screen.getByRole('link', { name: 'Open Console' });
    expect(consoleLink.getAttribute('href')).toBe('/console/');
  });

  it('falls back to Discord @me link, shows Services starting pill, and shows active Tailscale Funnel', async () => {
    const client = makeMockClient({
      getStatus: vi.fn().mockResolvedValue({
        mode: 'first_boot',
        mode_info: { mode: 'first_boot', has_git_repository: true },
        cluster: makeCluster(false),
        funnel_fqdn: 'aerial.tailnet.ts.net',
        configured_keys: { TAILSCALE_AUTHKEY: true },
      }),
    });
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Aerial',
      discordChannelId: '',
      discordChannelName: '',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByText('Services starting')).toBeTruthy();
      expect(screen.getByText('HTTPS webhooks active')).toBeTruthy();
    });

    const discordLink = screen.getByRole('link', { name: 'Open Discord' });
    expect(discordLink.getAttribute('href')).toBe('https://discord.com/channels/@me');
    expect(screen.queryByRole('link', { name: 'Open in browser' })).toBeNull();
    expect(client.runTestTurn).not.toHaveBeenCalled();
  });

  it('shows active Cloudflare Tunnel when CLOUDFLARED_TUNNEL_TOKEN is configured without Tailscale Funnel', async () => {
    const client = makeMockClient({
      getStatus: vi.fn().mockResolvedValue({
        mode: 'day2',
        mode_info: { mode: 'day2', has_git_repository: true },
        cluster: makeCluster(true),
        configured_keys: { CLOUDFLARED_TUNNEL_TOKEN: true },
      }),
    });
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Aerial',
      discordChannelId: '',
      discordChannelName: '',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByText('Cloudflare Tunnel')).toBeTruthy();
      expect(screen.getByText('HTTPS webhooks active')).toBeTruthy();
    });
  });

  it('labels public webhook as Cloudflare Tunnel when both providers are configured unless Tailscale is chosen', async () => {
    const client = makeMockClient({
      getStatus: vi.fn().mockResolvedValue({
        mode: 'day2',
        mode_info: { mode: 'day2', has_git_repository: true },
        cluster: makeCluster(true),
        funnel_fqdn: 'aerial.tailnet.ts.net',
        configured_keys: {
          TAILSCALE_AUTHKEY: true,
          CLOUDFLARED_TUNNEL_TOKEN: true,
        },
      }),
    });
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Aerial',
      discordChannelId: '',
      discordChannelName: '',
      webhookProvider: null,
    });

    const { rerender } = render(<ReadyStep />);
    await waitFor(() => {
      expect(screen.getByText('Cloudflare Tunnel')).toBeTruthy();
    });

    useWizardStore.setState({ webhookProvider: 'tailscale' });
    rerender(<ReadyStep />);
    await waitFor(() => {
      expect(screen.getByText('Tailscale Funnel')).toBeTruthy();
    });
  });

  it('never emits malformed discord:// URL when guildId is missing or non-snowflake', async () => {
    const client = makeMockClient({
      getStatus: vi.fn().mockResolvedValue({
        mode: 'day2',
        cluster: makeCluster(true),
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_channel: {
          id: '111222333444555666',
          name: 'suletta-dev',
          guild_id: '',
        },
      }),
    });
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Nova',
      discordChannelId: '111222333444555666',
      discordChannelName: 'suletta-dev',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(client.getStatus).toHaveBeenCalledTimes(1);
    });

    const discordLink = screen.getByRole('link', { name: 'Open Discord' });
    expect(discordLink.getAttribute('href')).toBe('https://discord.com/channels/@me');
    expect(discordLink.getAttribute('href')).not.toContain('discord://');
    expect(screen.queryByRole('link', { name: 'Open in browser' })).toBeNull();
  });

  it('renders error banner with Retry button on failure without hiding layout', async () => {
    const runTestTurn = vi
      .fn()
      .mockRejectedValueOnce(new Error('Eri offline'))
      .mockResolvedValueOnce({ enqueued: true, status: 'queued', channel_id: '111' });
    const provisionClusterHeartbeat = vi
      .fn()
      .mockRejectedValueOnce(new Error('Haro unreachable'))
      .mockResolvedValueOnce({ cluster_heartbeat_status: 'provisioned' });

    const client = makeMockClient({
      runTestTurn,
      provisionClusterHeartbeat,
    });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111',
      discordChannelName: 'general',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      const alert = screen.getByRole('alert');
      expect(alert.textContent).toContain('Intro message: Eri offline');
      expect(alert.textContent).toContain('Health alerts: Haro unreachable');
    });

    expect(screen.getByRole('heading', { name: 'Nova is live!' })).toBeTruthy();
    expect(screen.getByText('#general · Intro failed')).toBeTruthy();
    expect(screen.getByText('Activation failed')).toBeTruthy();
    const badge = screen.getByText('Needs attention');
    expect(badge.getAttribute('data-tone')).toBe('warn');
    expect(screen.queryByText('All systems ready')).toBeNull();

    const discordItem = screen.getByText('Discord Bot').closest('li');
    const routinesItem = screen.getByText('Starter Routines').closest('li');
    expect(discordItem?.querySelector('[data-state="error"]')).not.toBeNull();
    expect(routinesItem?.querySelector('[data-state="error"]')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    await waitFor(() => {
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByText('#general · Intro sent')).toBeTruthy();
      expect(screen.getByText('Health alerts, briefs & proactive routines')).toBeTruthy();
    });
    expect(screen.getByText('All systems ready').getAttribute('data-tone')).toBe('ok');
    expect(discordItem?.querySelector('[data-state="error"]')).toBeNull();
    expect(routinesItem?.querySelector('[data-state="error"]')).toBeNull();
    expect(runTestTurn).toHaveBeenCalledTimes(2);
    expect(provisionClusterHeartbeat).toHaveBeenCalledTimes(2);
  });

  it('shows Needs attention and error icon only on Starter Routines when morning brief fails', async () => {
    const client = makeMockClient({
      provisionMorningBrief: vi.fn().mockRejectedValue(new Error('Haro RBAC denied')),
    });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111',
      discordChannelName: 'general',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Morning brief: Haro RBAC denied');
    });

    expect(screen.getByText('Needs attention').getAttribute('data-tone')).toBe('warn');
    expect(screen.queryByText('All systems ready')).toBeNull();

    const discordItem = screen.getByText('Discord Bot').closest('li');
    const routinesItem = screen.getByText('Starter Routines').closest('li');
    expect(discordItem?.querySelector('[data-state="error"]')).toBeNull();
    expect(routinesItem?.querySelector('[data-state="error"]')).not.toBeNull();
  });

  it('shows Needs attention and Week ahead error when week ahead provisioning fails', async () => {
    const client = makeMockClient({
      provisionWeekAhead: vi.fn().mockRejectedValue(new Error('Haro timeout')),
    });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111',
      discordChannelName: 'general',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Week ahead: Haro timeout');
    });

    expect(screen.getByText('Needs attention').getAttribute('data-tone')).toBe('warn');
    const routinesItem = screen.getByText('Starter Routines').closest('li');
    expect(routinesItem?.querySelector('[data-state="error"]')).not.toBeNull();
  });

  it('shows Needs attention and Proactive routines error when proactive routines provisioning fails', async () => {
    const client = makeMockClient({
      provisionProactiveRoutines: vi.fn().mockRejectedValue(new Error('Haro unavailable')),
    });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111',
      discordChannelName: 'general',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Proactive routines: Haro unavailable');
    });

    expect(screen.getByText('Needs attention').getAttribute('data-tone')).toBe('warn');
    const routinesItem = screen.getByText('Starter Routines').closest('li');
    expect(routinesItem?.querySelector('[data-state="error"]')).not.toBeNull();
  });

  it('shows Needs attention and error icon only on Discord Bot when intro activation fails', async () => {
    const client = makeMockClient({
      runTestTurn: vi.fn().mockRejectedValue(new Error('Eri offline')),
    });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111',
      discordChannelName: 'general',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Intro message: Eri offline');
    });

    expect(screen.getByText('Needs attention').getAttribute('data-tone')).toBe('warn');
    expect(screen.queryByText('All systems ready')).toBeNull();

    const discordItem = screen.getByText('Discord Bot').closest('li');
    const routinesItem = screen.getByText('Starter Routines').closest('li');
    expect(discordItem?.querySelector('[data-state="error"]')).not.toBeNull();
    expect(routinesItem?.querySelector('[data-state="error"]')).toBeNull();
  });

  it('supports Resend intro and footer navigation links', async () => {
    const client = makeMockClient();
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111222333',
      discordChannelName: 'ops',
    });

    render(<ReadyStep />);

    await waitFor(() => {
      expect(client.runTestTurn).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Resend intro' }));
    await waitFor(() => {
      expect(client.runTestTurn).toHaveBeenCalledTimes(2);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect more apps' }));
    expect(useWizardStore.getState().currentStep).toBe(6);

    fireEvent.click(screen.getByRole('button', { name: 'Re-run setup' }));
    expect(useWizardStore.getState().currentStep).toBe(1);
  });

  it('skips duplicate activation on remount for an already-activated channel while keeping Resend intro working', async () => {
    const client = makeMockClient();
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111222333444555666',
      discordChannelName: 'suletta-dev',
    });

    const { unmount } = render(<ReadyStep />);
    await waitFor(() => {
      expect(window.localStorage.getItem('aerial-setup-ready-activated-channel')).toBe(
        '111222333444555666',
      );
    });
    expect(client.runTestTurn).toHaveBeenCalledTimes(1);
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledTimes(1);
    expect(client.provisionMorningBrief).toHaveBeenCalledTimes(1);
    unmount();

    // Remounting for the same channel should not re-fire activation endpoints.
    render(<ReadyStep />);
    expect(screen.getByText('#suletta-dev · Intro sent')).toBeTruthy();
    expect(screen.getByText('Health alerts, briefs & proactive routines')).toBeTruthy();
    expect(client.runTestTurn).toHaveBeenCalledTimes(1);
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledTimes(1);
    expect(client.provisionMorningBrief).toHaveBeenCalledTimes(1);

    // Explicit Resend intro still works.
    fireEvent.click(screen.getByRole('button', { name: 'Resend intro' }));
    await waitFor(() => {
      expect(client.runTestTurn).toHaveBeenCalledTimes(2);
    });

    // Late hydration of an already-activated channel after mount also skips duplicate activation.
    cleanup();
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '',
      discordChannelName: 'suletta-dev',
    });
    render(<ReadyStep />);
    useWizardStore.setState({ discordChannelId: '111222333444555666' });
    await waitFor(() => {
      expect(screen.getByText('#suletta-dev · Intro sent')).toBeTruthy();
    });
    expect(client.runTestTurn).toHaveBeenCalledTimes(2);
  });

  it('shows Services starting badge in day2 mode when pods are not all ready', () => {
    const client = makeMockClient();
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '',
      status: {
        mode: 'day2',
        cluster: makeCluster(false),
      },
    });

    const { rerender } = render(<ReadyStep />);
    expect(screen.getByText('Services starting')).toBeTruthy();

    useWizardStore.setState({
      status: {
        mode: 'day2',
        cluster: makeCluster(true),
      },
    });
    rerender(<ReadyStep />);
    expect(screen.queryByText('Services starting')).toBeNull();
  });

  it('polls refreshStatus while pods are starting, pauses when hidden, and stops once all pods are ready', async () => {
    const getStatus = vi
      .fn()
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(false),
        configured_keys: {},
      })
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(false),
        configured_keys: {},
      })
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(true),
        configured_keys: {},
      });

    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      discordChannelId: '',
      status: null,
    });

    vi.useFakeTimers();
    render(<ReadyStep />);

    await act(async () => {
      await Promise.resolve();
    });
    expect(getStatus).toHaveBeenCalledTimes(1);
    expect(screen.getByText('Services starting')).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(getStatus).toHaveBeenCalledTimes(2);
    expect(screen.getByText('Services starting')).toBeTruthy();

    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).toHaveBeenCalledTimes(2);

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(getStatus).toHaveBeenCalledTimes(3);
    expect(screen.getByText('All systems ready')).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).toHaveBeenCalledTimes(3);
  });

  it('defers cluster polling when mounted hidden until tab becomes visible', async () => {
    const getStatus = vi
      .fn()
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(false),
        configured_keys: {},
      })
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(true),
        configured_keys: {},
      });

    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      discordChannelId: '',
      status: null,
    });

    vi.useFakeTimers();
    render(<ReadyStep />);
    await act(async () => {
      await Promise.resolve();
    });
    expect(getStatus).toHaveBeenCalledTimes(1);

    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).toHaveBeenCalledTimes(1);

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(getStatus).toHaveBeenCalledTimes(2);
    expect(screen.getByText('All systems ready')).toBeTruthy();
  });

  it('updates subtitle copy across pending, error, and sent intro states', async () => {
    let rejectIntro!: (err: Error) => void;
    const runTestTurn = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise((_, reject) => {
            rejectIntro = reject;
          }),
      )
      .mockResolvedValueOnce({
        enqueued: true,
        status: 'queued',
        channel_id: '111',
      });

    useWizardStore.setState({
      apiClient: makeMockClient({ runTestTurn }),
      discordChannelId: '111',
      discordChannelName: 'ops',
    });

    render(<ReadyStep />);
    expect(
      await screen.findByText(
        'Sending an intro message to #ops… Head over to Discord to start chatting, or close this window anytime.',
      ),
    ).toBeTruthy();

    rejectIntro(new Error('Eri offline'));
    await waitFor(() => {
      expect(
        screen.getByText(
          'Setup is complete, though the intro message to #ops failed to send. You can retry below or head straight to Discord.',
        ),
      ).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(
        screen.getByText(
          'We sent an intro message to #ops. Head over to Discord to start chatting, or close this window anytime.',
        ),
      ).toBeTruthy();
    });
  });

  it('defers intro activation while services are starting, renders dynamic engine and apps, and copies starter prompt chips', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const runTestTurn = vi.fn().mockResolvedValue({
      enqueued: true,
      status: 'queued',
      channel_id: '111',
    });
    const getStatus = vi.fn().mockResolvedValue({
      mode: 'first_boot',
      cluster: makeCluster(false),
      configured_keys: {
        CLAUDE_CODE_OAUTH_TOKEN: true,
        GOOGLE_OAUTH_CLIENT_SECRET: true,
        HA_TOKEN: true,
        CLOUDFLARE_MCP_TOKEN: true,
        BSKY_MAIN_APP_PASSWORD: true,
        X_OAUTH_CLIENT_SECRET: true,
        TWILIO_AUTH_TOKEN: true,
      },
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ runTestTurn, getStatus }),
      assistantName: 'Aerial',
      discordChannelId: '111',
      discordChannelName: 'ops',
      status: {
        mode: 'first_boot',
        cluster: makeCluster(false),
        configured_keys: {
          CLAUDE_CODE_OAUTH_TOKEN: true,
          GOOGLE_OAUTH_CLIENT_SECRET: true,
          HA_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
          BSKY_MAIN_APP_PASSWORD: true,
          X_OAUTH_CLIENT_SECRET: true,
          TWILIO_AUTH_TOKEN: true,
        },
      },
    });

    render(<ReadyStep />);
    expect(runTestTurn).not.toHaveBeenCalled();
    expect(screen.getAllByText(/Waiting for services/).length).toBeGreaterThan(0);
    expect(screen.getByText('Claude')).toBeTruthy();
    expect(screen.getByText('Google, Home Assistant, Cloudflare, Bluesky, X, Twilio')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Check my calendar for today' }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('Check my calendar for today');
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Set a reminder for tomorrow at 9 AM' }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('Set a reminder for tomorrow at 9 AM');
    });
    writeText.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(screen.getByRole('button', { name: 'Hey Aerial, what can you help me with?' }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('Hey Aerial, what can you help me with?');
      expect(screen.getByRole('button', { name: 'Copy failed' })).toBeTruthy();
    });

    useWizardStore.setState({
      status: {
        mode: 'first_boot',
        cluster: makeCluster(true),
        configured_keys: { CLAUDE_CODE_OAUTH_TOKEN: true, GOOGLE_OAUTH_CLIENT_SECRET: true },
      },
    });

    await waitFor(() => {
      expect(runTestTurn).toHaveBeenCalledWith('111');
    });
  });

  it('defers activation and polls when status.cluster is missing until all_ready becomes true', async () => {
    const getStatus = vi
      .fn()
      .mockResolvedValueOnce({
        mode: 'first_boot',
        configured_keys: { DISCORD_BOT_TOKEN: true },
      })
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(false),
        configured_keys: { DISCORD_BOT_TOKEN: true },
      })
      .mockResolvedValueOnce({
        mode: 'first_boot',
        cluster: makeCluster(true),
        configured_keys: { DISCORD_BOT_TOKEN: true },
      });

    const client = makeMockClient({ getStatus });
    useWizardStore.setState({
      apiClient: client,
      discordChannelId: '111222333444555666',
      discordChannelName: 'ops',
      status: null,
    });

    vi.useFakeTimers();
    render(<ReadyStep />);

    expect(screen.getByText('Services starting')).toBeTruthy();
    expect(client.runTestTurn).not.toHaveBeenCalled();
    expect(client.provisionClusterHeartbeat).not.toHaveBeenCalled();

    await act(async () => {
      await Promise.resolve();
    });
    expect(getStatus).toHaveBeenCalledTimes(1);
    expect(screen.getByText('Services starting')).toBeTruthy();
    expect(client.runTestTurn).not.toHaveBeenCalled();
    expect(client.provisionMorningBrief).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(getStatus).toHaveBeenCalledTimes(2);
    expect(screen.getByText('Services starting')).toBeTruthy();
    expect(client.runTestTurn).not.toHaveBeenCalled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(getStatus).toHaveBeenCalledTimes(3);
    expect(client.runTestTurn).toHaveBeenCalledWith('111222333444555666');
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledTimes(1);
    expect(client.provisionMorningBrief).toHaveBeenCalledTimes(1);
    expect(client.provisionWeekAhead).toHaveBeenCalledTimes(1);
    expect(client.provisionProactiveRoutines).toHaveBeenCalledTimes(1);
  });
});

describe('resolveConsoleHref', () => {
  it('rewrites NodePort 30090 to the configured desktop VM gateway port', () => {
    expect(resolveConsoleHref({ protocol: 'http:', hostname: '192.0.2.42', port: '30090' }, '30080')).toBe(
      'http://192.0.2.42:30080/console/',
    );
  });

  it('rewrites NodePort 30090 to port 80 on bare k3s when gatewayPort is unset or 80', () => {
    expect(resolveConsoleHref({ protocol: 'http:', hostname: '192.0.2.42', port: '30090' })).toBe(
      'http://192.0.2.42/console/',
    );
    expect(resolveConsoleHref({ protocol: 'http:', hostname: '192.0.2.42', port: '30090' }, '80')).toBe(
      'http://192.0.2.42/console/',
    );
  });

  it('returns relative /console/ for default empty port', () => {
    expect(resolveConsoleHref({ protocol: 'https:', hostname: 'aerial.tailnet.ts.net', port: '' }, '30080')).toBe(
      '/console/',
    );
  });

  it('returns relative /console/ when already on gateway port 30080', () => {
    expect(resolveConsoleHref({ protocol: 'http:', hostname: '127.0.0.1', port: '30080' }, '30080')).toBe(
      '/console/',
    );
  });
});
