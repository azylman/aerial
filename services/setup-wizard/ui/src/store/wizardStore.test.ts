import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient, type SetupApiClient } from '../api/client';
import {
  canNavigateToStep,
  computeInitialStep,
  deriveCompletedSteps,
  parseStepFromSearch,
  readStoredAddonDrafts,
  readStoredQueueIndex,
  readStoredSavedAddons,
  readStoredSelectedAddons,
  readStoredWebhookProvider,
  resolveActiveWebhookProvider,
  safeLocalStorageGet,
  safeLocalStorageRemove,
  safeLocalStorageSet,
  syncStepQueryParam,
  useWizardStore,
} from './wizardStore';

describe('wizardStore', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.history.replaceState(null, '', '/setup/');
    useWizardStore.setState({
      view: { kind: 'loading' },
      activeView: 'step',
      status: null,
      currentStep: 1,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      discordChannelId: '',
      discordChannelName: '',
      selectedAddons: [],
      savedAddons: {},
      addonDrafts: {},
      webhookProvider: null,
      theme: 'dark',
      banner: null,
    });
  });

  it('parses step query param safely', () => {
    expect(parseStepFromSearch('?step=3')).toBe(3);
    expect(parseStepFromSearch('?step=8')).toBe(8);
    expect(parseStepFromSearch('?step=9')).toBeNull();
    expect(parseStepFromSearch('?step=0')).toBeNull();
    expect(parseStepFromSearch('?step=99')).toBeNull();
    expect(parseStepFromSearch('')).toBeNull();
  });

  it('derives completed steps and auto-jumps without trapping users on optional Step 5', () => {
    const partial = {
      mode: 'day2' as const,
      configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
    };
    const completed = deriveCompletedSteps(partial);
    expect(completed[1]).toBe(true);
    expect(completed[2]).toBe(true);
    expect(completed[3]).toBe(true);
    expect(completed[4]).toBe(false);
    expect(completed[5]).toBe(false);
    expect(computeInitialStep(partial, null)).toBe(4);
    expect(computeInitialStep(partial, 2)).toBe(2);

    // On first_boot, after engines are configured and Funnel is not skipped, land on Step 5.
    const firstBootFunnel = {
      mode: 'first_boot' as const,
      mode_info: { mode: 'first_boot' as const, has_git_repository: true },
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        ANTIGRAVITY_OAUTH_TOKEN: true,
      },
    };
    expect(deriveCompletedSteps(firstBootFunnel)[4]).toBe(true);
    expect(deriveCompletedSteps(firstBootFunnel)[5]).toBe(false);
    expect(deriveCompletedSteps(firstBootFunnel)[8]).toBe(true);
    expect(computeInitialStep(firstBootFunnel, null)).toBe(5);

    // Skipping Funnel persists flag and advances initial step past Step 5 to Step 6.
    useWizardStore.getState().markFunnelSkipped();
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBe('1');
    expect(computeInitialStep(firstBootFunnel, null)).toBe(6);

    // Clear skip flag and verify Day-2 mode also skips optional Step 5.
    window.localStorage.clear();
    const agyOAuthDone = {
      mode: 'day2' as const,
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        ANTIGRAVITY_OAUTH_TOKEN: true,
      },
    };
    expect(deriveCompletedSteps(agyOAuthDone)[4]).toBe(true);
    expect(computeInitialStep(agyOAuthDone, null)).toBe(6);

    // Funnel configured marks Step 5 completed.
    const funnelConfigured = {
      mode: 'first_boot' as const,
      mode_info: { mode: 'first_boot' as const, has_git_repository: true },
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        TAILSCALE_AUTHKEY: true,
      },
    };
    expect(deriveCompletedSteps(funnelConfigured)[5]).toBe(true);
    expect(computeInitialStep(funnelConfigured, null)).toBe(6);

    // Cloudflare Tunnel configured also marks Step 5 completed.
    const cloudflaredConfigured = {
      mode: 'first_boot' as const,
      mode_info: { mode: 'first_boot' as const, has_git_repository: true },
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        CLOUDFLARED_TUNNEL_TOKEN: true,
      },
    };
    expect(deriveCompletedSteps(cloudflaredConfigured)[5]).toBe(true);
    expect(computeInitialStep(cloudflaredConfigured, null)).toBe(6);

    // When addons are configured, Step 5 is skipped even on first_boot without TAILSCALE_AUTHKEY.
    const addonsConfiguredFirstBoot = {
      mode: 'first_boot' as const,
      mode_info: { mode: 'first_boot' as const, has_git_repository: true },
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        GOOGLE_OAUTH_CLIENT_SECRET: true,
      },
    };
    expect(computeInitialStep(addonsConfiguredFirstBoot, null)).toBe(8);

    const allDone = {
      mode: 'day2' as const,
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        GOOGLE_OAUTH_CLIENT_SECRET: true,
      },
    };
    expect(computeInitialStep(allDone, null)).toBe(8);
  });

  it('hydrates from server status, updates assistant name/avatar, and syncs ?step=N', async () => {
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'first_boot',
            configured_keys: { DISCORD_BOT_TOKEN: true },
            discord_bot: {
              id: '1',
              username: 'nova',
              suggested_name: 'Nova',
              avatar_url: 'https://cdn.example/nova.png',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate();
    const state = useWizardStore.getState();
    expect(state.view.kind).toBe('ready');
    expect(state.assistantName).toBe('Nova');
    expect(state.avatarUrl).toBe('https://cdn.example/nova.png');
    expect(state.currentStep).toBe(3);
    expect(window.location.search).toBe('?step=3');
  });

  it('switches to error view on API failure and supports UI actions', async () => {
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () => new Response('boom', { status: 502 })),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate({ respectQueryStep: false });
    expect(useWizardStore.getState().view).toEqual({ kind: 'error', message: 'boom' });

    const nonErrClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () => {
        throw 'string-error';
      }),
    });
    useWizardStore.getState().setApiClient(nonErrClient);
    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().view).toEqual({
      kind: 'error',
      message: 'Unable to reach Setup Wizard API',
    });

    useWizardStore.getState().setAssistantName('Suletta');
    expect(useWizardStore.getState().assistantName).toBe('Suletta');
    useWizardStore.getState().setAssistantName('   ');
    expect(useWizardStore.getState().assistantName).toBe('Aerial');
    useWizardStore.getState().setAvatarUrl('https://cdn.example/s.png');
    expect(useWizardStore.getState().avatarUrl).toBe('https://cdn.example/s.png');
    useWizardStore.getState().setAvatarUrl(null);
    expect(useWizardStore.getState().avatarUrl).toBeNull();
    useWizardStore.getState().setTimezone('America/New_York');
    expect(useWizardStore.getState().timezone).toBe('America/New_York');
    expect(window.localStorage.getItem('aerial-setup-timezone')).toBe('America/New_York');
    useWizardStore.getState().setTimezone('   ');
    expect(useWizardStore.getState().timezone).toBe('   ');
    useWizardStore.getState().setDiscordChannelId('123456789');
    expect(useWizardStore.getState().discordChannelId).toBe('123456789');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe('123456789');
    useWizardStore.getState().setDiscordChannelName('suletta-dev');
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('suletta-dev');
    // Same trimmed ID keeps resolved name
    useWizardStore.getState().setDiscordChannelId(' 123456789 ');
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
    // Different trimmed ID clears resolved name
    useWizardStore.getState().setDiscordChannelId('987654321');
    expect(useWizardStore.getState().discordChannelName).toBe('');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBeNull();
    useWizardStore.getState().setDiscordChannelName('   ');
    expect(useWizardStore.getState().discordChannelName).toBe('');
    useWizardStore.getState().setDiscordChannelId('   ');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBeNull();
    useWizardStore.getState().setSelectedAddons(['google', 'bluesky']);
    expect(useWizardStore.getState().selectedAddons).toEqual(['google', 'bluesky']);
    useWizardStore.getState().setBanner({ variant: 'info', message: 'Heads up' });
    expect(useWizardStore.getState().banner?.message).toBe('Heads up');
    useWizardStore.getState().toggleTheme();
    expect(useWizardStore.getState().theme).toBe('light');
    useWizardStore.getState().toggleTheme();
    expect(useWizardStore.getState().theme).toBe('dark');
  });

  it('best-effort resolves discordChannelName on hydrate when Discord is configured', async () => {
    useWizardStore.setState({
      discordChannelId: '123456789012345678',
      discordChannelName: '',
    });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith('/status')) {
        return new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { DISCORD_BOT_TOKEN: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({ id: '123456789012345678', name: 'aerial-dev', guild_name: 'Home' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    await useWizardStore.getState().hydrate();
    await vi.waitFor(() => {
      expect(useWizardStore.getState().discordChannelName).toBe('aerial-dev');
    });
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('aerial-dev');
  });

  it('hydrates discordChannelId and discordChannelName from status.discord_channel when localStorage is empty', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          mode: 'day2',
          configured_keys: { DISCORD_BOT_TOKEN: true },
          discord_channel: {
            id: '123456789012345678',
            name: '#aerial-dev',
            guild_id: '987654321098765432',
            guild_name: 'Home',
          },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    await useWizardStore.getState().hydrate();
    const state = useWizardStore.getState();
    expect(state.discordChannelId).toBe('123456789012345678');
    expect(state.discordChannelName).toBe('aerial-dev');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe('123456789012345678');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('aerial-dev');
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('preserves existing local discordChannelId over status.discord_channel on hydrate', async () => {
    useWizardStore.setState({
      discordChannelId: '999999999999999999',
      discordChannelName: 'custom-channel',
    });
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          mode: 'day2',
          configured_keys: { DISCORD_BOT_TOKEN: true },
          discord_channel: {
            id: '123456789012345678',
            name: 'aerial-dev',
          },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    await useWizardStore.getState().hydrate();
    const state = useWizardStore.getState();
    expect(state.discordChannelId).toBe('999999999999999999');
    expect(state.discordChannelName).toBe('custom-channel');
  });

  it('ignores blank status.discord_channel id or name on hydrate', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      new Response(
        JSON.stringify({
          mode: 'day2',
          configured_keys: { DISCORD_BOT_TOKEN: true },
          discord_channel: {
            id: '   ',
            name: '   ',
          },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));

    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().discordChannelId).toBe('');
    expect(useWizardStore.getState().discordChannelName).toBe('');

    const emptyNameClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: {},
            discord_channel: {
              id: '123456789012345678',
              name: '   ',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.setState({ discordChannelId: '', discordChannelName: '' });
    useWizardStore.getState().setApiClient(emptyNameClient);
    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().discordChannelId).toBe('123456789012345678');
    expect(useWizardStore.getState().discordChannelName).toBe('');
  });

  it('refreshStatus updates status and missing channel info without changing view or currentStep', async () => {
    useWizardStore.setState({
      view: { kind: 'ready' },
      currentStep: 8,
      discordChannelId: '',
      discordChannelName: '',
    });

    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            mode_info: { mode: 'day2', has_git_repository: true },
            cluster: {
              all_ready: true,
              components: [
                {
                  name: 'eri',
                  namespace: 'default',
                  present: true,
                  ready: true,
                  ready_replicas: 1,
                  desired_replicas: 1,
                },
              ],
            },
            funnel_fqdn: 'aerial.tailnet.ts.net',
            configured_keys: {
              DISCORD_BOT_TOKEN: true,
              GITHUB_APP_PRIVATE_KEY: true,
              GEMINI_HARNESS_API_KEY: true,
              TAILSCALE_AUTHKEY: true,
            },
            discord_channel: {
              id: '555666777888999000',
              name: '#aerial-ops',
              guild_id: '111222333444555666',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().refreshStatus();
    const state = useWizardStore.getState();
    expect(state.view).toEqual({ kind: 'ready' });
    expect(state.currentStep).toBe(8);
    expect(state.status?.funnel_fqdn).toBe('aerial.tailnet.ts.net');
    expect(state.completedSteps[5]).toBe(true);
    expect(state.discordChannelId).toBe('555666777888999000');
    expect(state.discordChannelName).toBe('aerial-ops');
  });

  it('refreshStatus swallows API errors silently', async () => {
    useWizardStore.setState({
      view: { kind: 'ready' },
      currentStep: 8,
    });
    const failingClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () => new Response('boom', { status: 500 })),
    });
    useWizardStore.getState().setApiClient(failingClient);

    await expect(useWizardStore.getState().refreshStatus()).resolves.toBeUndefined();
    expect(useWizardStore.getState().view).toEqual({ kind: 'ready' });
    expect(useWizardStore.getState().currentStep).toBe(8);
  });

  it('refreshStatus preserves omitted Bluesky/Twilio keys and honors explicit false values', async () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: {
          BSKY_MAIN_APP_PASSWORD: true,
          TWILIO_AUTH_TOKEN: true,
          HA_TOKEN: true,
        },
      },
    });
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: {
              GOOGLE_OAUTH_CLIENT_SECRET: true,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys).toEqual({
      GOOGLE_OAUTH_CLIENT_SECRET: true,
      BSKY_MAIN_APP_PASSWORD: true,
      TWILIO_AUTH_TOKEN: true,
    });

    // When /api/status explicitly returns false for a key, honor false.
    const explicitFalseClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: {
              TWILIO_AUTH_TOKEN: false,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(explicitFalseClient);
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys?.['TWILIO_AUTH_TOKEN']).toBe(false);
    expect(useWizardStore.getState().status?.configured_keys?.['BSKY_MAIN_APP_PASSWORD']).toBe(true);

    // Works even when server omits configured_keys completely.
    const emptyKeysClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(JSON.stringify({ mode: 'day2' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    });
    useWizardStore.getState().setApiClient(emptyKeysClient);
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys).toEqual({
      BSKY_MAIN_APP_PASSWORD: true,
    });
  });

  it('refreshStatus keeps a newer funnel_fqdn pushed during an in-flight GET and clears stale fqdn when omitted otherwise', async () => {
    let resolveStatus!: (res: Response) => void;
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(
        () =>
          new Promise<Response>((resolve) => {
            resolveStatus = resolve;
          }),
      ),
    });
    useWizardStore.setState({
      apiClient: client,
      status: { mode: 'first_boot' },
    });

    const pending = useWizardStore.getState().refreshStatus();
    useWizardStore.getState().setFunnelFqdn('live-from-webhook.tail123.ts.net');
    resolveStatus(
      new Response(JSON.stringify({ mode: 'first_boot' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    await pending;
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('live-from-webhook.tail123.ts.net');

    // Omitted funnel_fqdn preserves the known value; a non-empty server value replaces it.
    const omittedClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(JSON.stringify({ mode: 'first_boot' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    });
    useWizardStore.getState().setApiClient(omittedClient);
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('live-from-webhook.tail123.ts.net');

    const updatedClient = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(JSON.stringify({ mode: 'first_boot', funnel_fqdn: 'next.tail123.ts.net' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    });
    useWizardStore.getState().setApiClient(updatedClient);
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('next.tail123.ts.net');

    useWizardStore.getState().setFunnelPrSkipped(true);
    expect(useWizardStore.getState().funnelPrSkipped).toBe(true);
    useWizardStore.getState().setFunnelPrSkipped(false);
    expect(useWizardStore.getState().funnelPrSkipped).toBe(false);
  });

  it('persists webhookProvider and resolves the active provider consistently', () => {
    expect(readStoredWebhookProvider()).toBeNull();
    window.localStorage.setItem('aerial-setup-webhook-provider', 'invalid');
    expect(readStoredWebhookProvider()).toBeNull();

    useWizardStore.getState().setWebhookProvider('tailscale');
    expect(readStoredWebhookProvider()).toBe('tailscale');
    expect(useWizardStore.getState().webhookProvider).toBe('tailscale');

    useWizardStore.getState().setWebhookProvider(null);
    expect(window.localStorage.getItem('aerial-setup-webhook-provider')).toBeNull();
    expect(useWizardStore.getState().webhookProvider).toBeNull();

    expect(resolveActiveWebhookProvider(null, 'tailscale')).toBeNull();
    expect(
      resolveActiveWebhookProvider(
        { mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true } },
        'cloudflared',
      ),
    ).toBe('tailscale');
    expect(
      resolveActiveWebhookProvider(
        { mode: 'day2', configured_keys: { CLOUDFLARED_TUNNEL_TOKEN: true } },
        'tailscale',
      ),
    ).toBe('cloudflared');
    expect(
      resolveActiveWebhookProvider(
        {
          mode: 'day2',
          configured_keys: { TAILSCALE_AUTHKEY: true, CLOUDFLARED_TUNNEL_TOKEN: true },
        },
        null,
      ),
    ).toBe('cloudflared');
    expect(
      resolveActiveWebhookProvider(
        {
          mode: 'day2',
          configured_keys: { TAILSCALE_AUTHKEY: true, CLOUDFLARED_TUNNEL_TOKEN: true },
        },
        'tailscale',
      ),
    ).toBe('tailscale');
  });

  it('persists selectedAddons and addonQueueIndex and resets queueIndex when selection changes', () => {
    expect(readStoredSelectedAddons()).toEqual([]);
    expect(readStoredQueueIndex()).toBe(0);

    window.localStorage.setItem('aerial-setup-selected-addons', 'not-json');
    expect(readStoredSelectedAddons()).toEqual([]);
    window.localStorage.setItem('aerial-setup-selected-addons', JSON.stringify({ not: 'array' }));
    expect(readStoredSelectedAddons()).toEqual([]);
    window.localStorage.setItem('aerial-setup-selected-addons', JSON.stringify(['google', 123, '  ', 'x']));
    expect(readStoredSelectedAddons()).toEqual(['google', 'x']);

    window.localStorage.setItem('aerial-setup-addon-queue-index', '-3');
    expect(readStoredQueueIndex()).toBe(0);
    window.localStorage.setItem('aerial-setup-addon-queue-index', '2');
    expect(readStoredQueueIndex()).toBe(2);

    useWizardStore.getState().setSelectedAddons(['google', 'x']);
    expect(window.localStorage.getItem('aerial-setup-selected-addons')).toBe(
      JSON.stringify(['google', 'x']),
    );
    expect(useWizardStore.getState().addonQueueIndex).toBe(0);

    useWizardStore.getState().setAddonQueueIndex(1);
    expect(useWizardStore.getState().addonQueueIndex).toBe(1);
    expect(window.localStorage.getItem('aerial-setup-addon-queue-index')).toBe('1');

    useWizardStore.getState().setAddonQueueIndex(-1);
    expect(useWizardStore.getState().addonQueueIndex).toBe(0);

    useWizardStore.getState().setSelectedAddons(['twilio']);
    expect(useWizardStore.getState().addonQueueIndex).toBe(0);
    expect(window.localStorage.getItem('aerial-setup-addon-queue-index')).toBe('0');

    useWizardStore.getState().setSelectedAddons([]);
    expect(window.localStorage.getItem('aerial-setup-selected-addons')).toBeNull();
  });

  it('setFunnelFqdn updates status.funnel_fqdn and ignores empty or unchanged values', () => {
    useWizardStore.setState({ status: null });
    useWizardStore.getState().setFunnelFqdn('   ');
    expect(useWizardStore.getState().status).toBeNull();

    useWizardStore.getState().setFunnelFqdn('  edge.tail123.ts.net  ');
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('edge.tail123.ts.net');

    const prevStatus = useWizardStore.getState().status;
    useWizardStore.getState().setFunnelFqdn('edge.tail123.ts.net');
    expect(useWizardStore.getState().status).toBe(prevStatus);

    useWizardStore.getState().setFunnelFqdn('updated.tail123.ts.net');
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('updated.tail123.ts.net');
  });

  it('safeLocalStorage wrappers swallow errors when storage is disabled', () => {
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled');
    });
    const setSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage disabled');
    });
    const removeSpy = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('storage disabled');
    });
    try {
      expect(safeLocalStorageGet('k')).toBeNull();
      expect(() => safeLocalStorageSet('k', 'v')).not.toThrow();
      expect(() => safeLocalStorageRemove('k')).not.toThrow();
    } finally {
      getSpy.mockRestore();
      setSpy.mockRestore();
      removeSpy.mockRestore();
    }
  });

  it('pushes history on setStep when step changes, clears banner, and uses replaceState when unchanged', () => {
    const pushSpy = vi.spyOn(window.history, 'pushState');
    const replaceSpy = vi.spyOn(window.history, 'replaceState');
    try {
      useWizardStore.setState({
        currentStep: 2,
        banner: { variant: 'error', message: 'Stale error' },
      });
      syncStepQueryParam(2);
      pushSpy.mockClear();
      replaceSpy.mockClear();

      useWizardStore.getState().setStep(3);
      expect(useWizardStore.getState().currentStep).toBe(3);
      expect(useWizardStore.getState().banner).toBeNull();
      expect(window.location.search).toBe('?step=3');
      expect(pushSpy).toHaveBeenCalledTimes(1);

      // Calling setStep with the same step does not push a duplicate history entry.
      useWizardStore.setState({ banner: { variant: 'info', message: 'Keep me' } });
      useWizardStore.getState().setStep(3);
      expect(pushSpy).toHaveBeenCalledTimes(1);
      expect(replaceSpy).toHaveBeenCalledTimes(1);
      expect(useWizardStore.getState().banner?.message).toBe('Keep me');
    } finally {
      pushSpy.mockRestore();
      replaceSpy.mockRestore();
    }
  });

  it('canNavigateToStep enforces prerequisites in first_boot and unlocks all steps in day2', () => {
    const noneDone = deriveCompletedSteps(null);
    expect(canNavigateToStep(1, noneDone, 'first_boot')).toBe(true);
    expect(canNavigateToStep(2, noneDone, 'first_boot')).toBe(true);
    expect(canNavigateToStep(3, noneDone, 'first_boot')).toBe(false);
    expect(canNavigateToStep(4, noneDone, 'first_boot')).toBe(false);
    expect(canNavigateToStep(8, noneDone, 'first_boot')).toBe(false);

    // Day-2 mode allows jumping anywhere.
    expect(canNavigateToStep(8, noneDone, 'day2')).toBe(true);
    expect(canNavigateToStep(4, noneDone, 'day2')).toBe(true);

    // Discord done unlocks step 3, but not 4-8 until repo is done.
    const discordOnly = { ...noneDone, 2: true };
    expect(canNavigateToStep(3, discordOnly, 'first_boot')).toBe(true);
    expect(canNavigateToStep(4, discordOnly, 'first_boot')).toBe(false);

    // Discord + repo done unlocks 4-8.
    const discordAndRepo = { ...noneDone, 2: true, 3: true };
    expect(canNavigateToStep(4, discordAndRepo, 'first_boot')).toBe(true);
    expect(canNavigateToStep(8, discordAndRepo, 'first_boot')).toBe(true);

    // Already-completed or current step is always reachable.
    expect(canNavigateToStep(6, { ...noneDone, 6: true }, 'first_boot')).toBe(true);
    expect(canNavigateToStep(5, noneDone, 'first_boot', 5)).toBe(true);
  });

  it('setDiscordChannel syncs guild_id and channel metadata into status.discord_channel and localStorage', () => {
    useWizardStore.getState().setDiscordChannel({
      id: '123456789012345678',
      name: '#aerial-dev',
      guild_id: '987654321098765432',
      guild_name: 'Asticassia',
    });

    const state = useWizardStore.getState();
    expect(state.discordChannelId).toBe('123456789012345678');
    expect(state.discordChannelName).toBe('aerial-dev');
    expect(state.status?.discord_channel).toEqual({
      id: '123456789012345678',
      name: 'aerial-dev',
      guild_id: '987654321098765432',
      guild_name: 'Asticassia',
    });
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe('123456789012345678');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('aerial-dev');

    // Empty fields and omitted guild metadata are handled cleanly.
    useWizardStore.getState().setDiscordChannel({ id: '   ', name: '   ' });
    expect(useWizardStore.getState().status?.discord_channel).toEqual({ id: '', name: '' });
  });

  it('persists and reads savedAddons safely from localStorage', () => {
    expect(readStoredSavedAddons()).toEqual({});
    window.localStorage.setItem('aerial-setup-saved-addons', 'not-json');
    expect(readStoredSavedAddons()).toEqual({});
    window.localStorage.setItem('aerial-setup-saved-addons', JSON.stringify(['not', 'object']));
    expect(readStoredSavedAddons()).toEqual({});
    window.localStorage.setItem(
      'aerial-setup-saved-addons',
      JSON.stringify({ google: true, skipped: false, '   ': true }),
    );
    expect(readStoredSavedAddons()).toEqual({ google: true });

    useWizardStore.getState().markAddonSaved('   ');
    useWizardStore.getState().markAddonSaved('google');
    useWizardStore.getState().markAddonSaved('cloudflare');
    expect(useWizardStore.getState().savedAddons).toEqual({ google: true, cloudflare: true });
    expect(readStoredSavedAddons()).toEqual({ google: true, cloudflare: true });
  });

  it('clears aerial-setup-* localStorage and resets mirrored state when cluster_id changes while preserving aerial-theme', async () => {
    window.localStorage.setItem('aerial-setup-cluster-id', 'cluster-old');
    window.localStorage.setItem('aerial-setup-assistant-name', 'OldBot');
    window.localStorage.setItem('aerial-setup-funnel-skipped', '1');
    window.localStorage.setItem('aerial-setup-discord-channel-id', '999999999999999999');
    window.localStorage.setItem('aerial-theme', 'light');
    useWizardStore.setState({
      assistantName: 'OldBot',
      avatarUrl: 'https://old.example/avatar.png',
      timezone: 'UTC',
      discordChannelId: '999999999999999999',
      discordChannelName: 'old-channel',
      selectedAddons: ['google'],
      addonQueueIndex: 1,
      savedAddons: { google: true },
    });

    const client = {
      getStatus: vi.fn().mockResolvedValue({
        mode: 'first_boot',
        cluster_id: 'cluster-new',
        infisical_ready: false,
        configured_keys: {},
      }),
    } as unknown as SetupApiClient;
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate({ respectQueryStep: false });

    const state = useWizardStore.getState();
    expect(window.localStorage.getItem('aerial-setup-cluster-id')).toBe('cluster-new');
    expect(window.localStorage.getItem('aerial-setup-assistant-name')).toBeNull();
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBeNull();
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(state.assistantName).toBe('Aerial');
    expect(state.avatarUrl).toBeNull();
    expect(state.discordChannelId).toBe('');
    expect(state.discordChannelName).toBe('');
    expect(state.selectedAddons).toEqual([]);
    expect(state.addonQueueIndex).toBe(0);
    expect(state.savedAddons).toEqual({});
  });

  it('clears legacy aerial-setup-* localStorage when aerial-setup-cluster-id is absent while preserving aerial-theme', async () => {
    window.localStorage.setItem('aerial-setup-assistant-name', 'LegacyBot');
    window.localStorage.setItem('aerial-setup-funnel-skipped', '1');
    window.localStorage.setItem('aerial-setup-discord-channel-id', '999999999999999999');
    window.localStorage.setItem('aerial-theme', 'light');
    useWizardStore.setState({
      assistantName: 'LegacyBot',
      avatarUrl: 'https://legacy.example/avatar.png',
      timezone: 'UTC',
      discordChannelId: '999999999999999999',
      discordChannelName: 'legacy-channel',
      selectedAddons: ['google'],
      addonQueueIndex: 1,
      savedAddons: { google: true },
    });

    const client = {
      getStatus: vi.fn().mockResolvedValue({
        mode: 'first_boot',
        cluster_id: 'cluster-fresh',
        infisical_ready: false,
        configured_keys: {},
      }),
    } as unknown as SetupApiClient;
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate({ respectQueryStep: false });

    const state = useWizardStore.getState();
    expect(window.localStorage.getItem('aerial-setup-cluster-id')).toBe('cluster-fresh');
    expect(window.localStorage.getItem('aerial-setup-assistant-name')).toBeNull();
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBeNull();
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBeNull();
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(state.assistantName).toBe('Aerial');
    expect(state.avatarUrl).toBeNull();
    expect(state.discordChannelId).toBe('');
    expect(state.discordChannelName).toBe('');
    expect(state.selectedAddons).toEqual([]);
    expect(state.addonQueueIndex).toBe(0);
    expect(state.savedAddons).toEqual({});
  });

  it('computeInitialStep does not skip Step 5 in day2 before Step 8 is complete', () => {
    // Repo completed (flips mode to day2), Discord not yet done -> Step 2
    expect(
      computeInitialStep(
        {
          mode: 'day2',
          configured_keys: { GITHUB_APP_PRIVATE_KEY: true },
        },
        null,
      ),
    ).toBe(2);

    // Discord + Repo + Engine done (Step 8 complete) in day2 -> skips Step 5 to Step 6
    expect(
      computeInitialStep(
        {
          mode: 'day2',
          configured_keys: {
            DISCORD_BOT_TOKEN: true,
            GITHUB_APP_PRIVATE_KEY: true,
            GEMINI_HARNESS_API_KEY: true,
          },
        },
        null,
      ),
    ).toBe(6);

    // Discord + Repo done, Engine NOT done -> Step 4
    expect(
      computeInitialStep(
        {
          mode: 'day2',
          configured_keys: {
            DISCORD_BOT_TOKEN: true,
            GITHUB_APP_PRIVATE_KEY: true,
          },
        },
        null,
      ),
    ).toBe(4);
  });

  it('persists non-secret addon drafts to localStorage and falls back cleanly on malformed JSON', () => {
    expect(readStoredAddonDrafts()).toEqual({});

    useWizardStore.getState().setAddonDraft('google', {
      clientId: 'cid-123.apps.googleusercontent.com',
      primaryEmail: 'owner@example.com',
      assistantEmail: 'bot@example.com',
      enableGmail: true,
      enableCalendar: false,
    });
    useWizardStore.getState().setAddonDraft('bluesky', {
      accounts: [
        { id: 1, alias: 'main', handle: 'aerial.bsky.social', requireApproval: true, watchEvents: true },
      ],
    });

    const raw = window.localStorage.getItem('aerial-setup-addon-drafts');
    expect(raw).toBeTruthy();
    expect(readStoredAddonDrafts()).toEqual({
      google: {
        clientId: 'cid-123.apps.googleusercontent.com',
        primaryEmail: 'owner@example.com',
        assistantEmail: 'bot@example.com',
        enableGmail: true,
        enableCalendar: false,
      },
      bluesky: {
        accounts: [
          { id: 1, alias: 'main', handle: 'aerial.bsky.social', requireApproval: true, watchEvents: true },
        ],
      },
    });

    // Malformed JSON and non-object shapes fall back to {}.
    window.localStorage.setItem('aerial-setup-addon-drafts', '{not-json');
    expect(readStoredAddonDrafts()).toEqual({});

    window.localStorage.setItem('aerial-setup-addon-drafts', '["invalid"]');
    expect(readStoredAddonDrafts()).toEqual({});

    // Unknown secret keys and invalid account entries in localStorage are stripped by the parser.
    window.localStorage.setItem(
      'aerial-setup-addon-drafts',
      JSON.stringify({
        google: { clientId: 123, enableGmail: 'yes' },
        bluesky: {
          accounts: [
            null,
            { id: 1, alias: 'main', handle: 'a.bsky.social', appPassword: 'secret', requireApproval: false, watchEvents: true },
            { id: 0, alias: 'bad-id', handle: 'b.bsky.social', requireApproval: true, watchEvents: false },
          ],
        },
        x: {
          clientId: 'x-cid',
          callbackBaseUrl: 'https://x.example.com',
          accounts: [
            'not-an-object',
            { id: 0, alias: 'bad' },
            { id: 2, alias: 'main', scopes: 'tweet.read', watchEvents: false },
          ],
        },
        twilio: {
          accountSid: 'AC123',
          fromNumber: '+15551234567',
          webhookBaseUrl: 'https://voice.example.com',
          smsAllowlist: '+15559998888',
        },
      }),
    );
    expect(readStoredAddonDrafts()).toEqual({
      google: {
        clientId: '',
        primaryEmail: '',
        assistantEmail: '',
        enableGmail: true,
        enableCalendar: true,
      },
      bluesky: {
        accounts: [{ id: 1, alias: 'main', handle: 'a.bsky.social', requireApproval: false, watchEvents: true }],
      },
      x: {
        clientId: 'x-cid',
        callbackBaseUrl: 'https://x.example.com',
        accounts: [{ id: 2, alias: 'main', scopes: 'tweet.read', watchEvents: false }],
      },
      twilio: {
        accountSid: 'AC123',
        fromNumber: '+15551234567',
        webhookBaseUrl: 'https://voice.example.com',
        smsAllowlist: '+15559998888',
      },
    });

    // Clearing all drafts removes the localStorage key.
    useWizardStore.getState().setAddonDraft('google', undefined);
    useWizardStore.getState().setAddonDraft('bluesky', undefined);
    expect(window.localStorage.getItem('aerial-setup-addon-drafts')).toBeNull();
  });

  it('clears addonDrafts and aerial-setup-addon-drafts on cluster switch in hydrate', async () => {
    window.localStorage.setItem('aerial-setup-cluster-id', 'cluster-old');
    useWizardStore.getState().setAddonDraft('twilio', {
      accountSid: 'AC123',
      fromNumber: '+15551234567',
      webhookBaseUrl: 'https://voice.example.com',
      smsAllowlist: '+15559998888',
    });
    expect(window.localStorage.getItem('aerial-setup-addon-drafts')).toBeTruthy();

    const client = {
      getStatus: vi.fn().mockResolvedValue({
        mode: 'first_boot',
        cluster_id: 'cluster-new',
        infisical_ready: false,
        configured_keys: {},
      }),
    } as unknown as SetupApiClient;
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate({ respectQueryStep: false });

    expect(window.localStorage.getItem('aerial-setup-addon-drafts')).toBeNull();
    expect(useWizardStore.getState().addonDrafts).toEqual({});
  });

  it('tracks navigationDirection on forward, backward, and same-step transitions', () => {
    useWizardStore.setState({ currentStep: 1, navigationDirection: 'forward' });

    useWizardStore.getState().setStep(4);
    expect(useWizardStore.getState().currentStep).toBe(4);
    expect(useWizardStore.getState().navigationDirection).toBe('forward');

    useWizardStore.getState().setStep(2);
    expect(useWizardStore.getState().currentStep).toBe(2);
    expect(useWizardStore.getState().navigationDirection).toBe('backward');

    // Re-selecting the current step preserves the last direction.
    useWizardStore.getState().setStep(2);
    expect(useWizardStore.getState().navigationDirection).toBe('backward');

    useWizardStore.getState().setStep(5);
    expect(useWizardStore.getState().navigationDirection).toBe('forward');
  });

  it('opens hub on day2 hydrate without ?step and supports openStepFromHub and openHub', async () => {
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () =>
        new Response(
          JSON.stringify({
            mode: 'day2',
            configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate({ respectQueryStep: true });
    expect(useWizardStore.getState().activeView).toBe('hub');
    expect(window.location.search).toBe('');

    useWizardStore.getState().openStepFromHub(4);
    expect(useWizardStore.getState().activeView).toBe('step');
    expect(useWizardStore.getState().currentStep).toBe(4);
    expect(useWizardStore.getState().navigationDirection).toBe('forward');
    expect(window.location.search).toBe('?step=4');

    useWizardStore.getState().openHub();
    expect(useWizardStore.getState().activeView).toBe('hub');
    expect(useWizardStore.getState().navigationDirection).toBe('backward');
    expect(window.location.search).toBe('');

    // Explicit ?step=3 on day2 opens step view directly.
    window.history.replaceState(null, '', '/setup/?step=3');
    await useWizardStore.getState().hydrate({ respectQueryStep: true });
    expect(useWizardStore.getState().activeView).toBe('step');
    expect(useWizardStore.getState().currentStep).toBe(3);
    expect(window.location.search).toBe('?step=3');
  });
});
