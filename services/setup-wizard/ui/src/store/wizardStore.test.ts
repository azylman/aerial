import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createApiClient, UnauthorizedError } from '../api/client';
import {
  computeInitialStep,
  deriveCompletedSteps,
  parseStepFromSearch,
  parseTokenFromSearch,
  readInitialSetupToken,
  stripTokenQueryParam,
  useWizardStore,
} from './wizardStore';

describe('wizardStore', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.history.replaceState(null, '', '/setup/');
    useWizardStore.setState({
      view: { kind: 'loading' },
      status: null,
      setupToken: null,
      currentStep: 1,
      completedSteps: deriveCompletedSteps(null),
      assistantName: 'Aerial',
      avatarUrl: null,
      discordChannelId: '',
      discordChannelName: '',
      selectedAddons: [],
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

    // When addons are configured, Step 5 is skipped even on first_boot without TAILSCALE_AUTHKEY.
    const addonsConfiguredFirstBoot = {
      mode: 'first_boot' as const,
      mode_info: { mode: 'first_boot' as const, has_git_repository: true },
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        GOOGLE_OAUTH_CLIENT_ID: true,
      },
    };
    expect(computeInitialStep(addonsConfiguredFirstBoot, null)).toBe(8);

    const allDone = {
      mode: 'day2' as const,
      configured_keys: {
        DISCORD_BOT_TOKEN: true,
        GITHUB_APP_PRIVATE_KEY: true,
        GEMINI_HARNESS_API_KEY: true,
        GOOGLE_OAUTH_CLIENT_ID: true,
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

  it('switches to auth_required on 401 and recovers on submitToken', async () => {
    let calls = 0;
    const client = createApiClient({
      getToken: () => useWizardStore.getState().setupToken,
      fetchImpl: vi.fn<typeof fetch>(async () => {
        calls++;
        if (calls === 1) {
          return new Response('unauthorized: missing token', { status: 401 });
        }
        return new Response(JSON.stringify({ mode: 'first_boot' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().view.kind).toBe('auth_required');

    await useWizardStore.getState().submitToken('valid-token');
    expect(useWizardStore.getState().view.kind).toBe('ready');
    expect(useWizardStore.getState().setupToken).toBe('valid-token');
    expect(window.localStorage.getItem('aerial-setup-token')).toBe('valid-token');
  });

  it('reads ?token=... on boot, strips it from the URL, persists it, and clears on 401', async () => {
    expect(parseTokenFromSearch('?token=abc123&step=4')).toBe('abc123');
    expect(parseTokenFromSearch('?token=%20%20')).toBeNull();
    expect(parseTokenFromSearch('')).toBeNull();

    window.history.replaceState(null, '', '/setup/?token=boot-secret&step=2');
    let sentToken: string | null = null;
    const client = createApiClient({
      getToken: () => useWizardStore.getState().setupToken,
      fetchImpl: vi.fn<typeof fetch>(async (_input, init) => {
        const headers = new Headers(init?.headers);
        sentToken = headers.get('X-Aerial-Setup-Token');
        return new Response(JSON.stringify({ mode: 'first_boot' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }),
    });
    useWizardStore.getState().setApiClient(client);

    await useWizardStore.getState().hydrate();
    expect(sentToken).toBe('boot-secret');
    expect(useWizardStore.getState().setupToken).toBe('boot-secret');
    expect(window.localStorage.getItem('aerial-setup-token')).toBe('boot-secret');
    expect(window.location.search).toBe('?step=2');

    // Subsequent reload without ?token restores from localStorage; stripping is a no-op.
    window.history.replaceState(null, '', '/setup/');
    stripTokenQueryParam();
    expect(readInitialSetupToken()).toBe('boot-secret');

    // Rejected token clears persisted storage and enters auth_required.
    const rejectClient = createApiClient({
      getToken: () => useWizardStore.getState().setupToken,
      fetchImpl: vi.fn<typeof fetch>(async () => new Response('unauthorized', { status: 401 })),
    });
    useWizardStore.getState().setApiClient(rejectClient);
    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().view.kind).toBe('auth_required');
    expect(useWizardStore.getState().setupToken).toBeNull();
    expect(window.localStorage.getItem('aerial-setup-token')).toBeNull();
  });

  it('switches to error view on non-401 failure and supports UI actions', async () => {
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
    await useWizardStore.getState().submitToken('   ');
    expect(useWizardStore.getState().setupToken).toBeNull();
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
    expect(new UnauthorizedError().status).toBe(401);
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
});
