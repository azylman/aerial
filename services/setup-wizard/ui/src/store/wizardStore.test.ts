import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import type { StatusResponse } from '../api/schemas';
import { jsonResponse, resetWizardStore, setMockFetch } from '../test/wizardFixtures';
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
  type WizardStepId,
} from './wizardStore';

const FIRST_BOOT_INFO = { mode: 'first_boot' as const, has_git_repository: true };

describe('wizardStore', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', '/setup/');
    resetWizardStore({ view: { kind: 'loading' }, activeView: 'step' });
  });

  it.each([
    ['?step=3', 3],
    ['?step=8', 8],
    ['?step=9', null],
    ['?step=0', null],
    ['?step=99', null],
    ['', null],
  ])('parseStepFromSearch(%j) -> %j', (search, expected) => {
    expect(parseStepFromSearch(search)).toBe(expected);
  });

  it('derives completed steps and auto-jumps without trapping users on optional Step 5', () => {
    const partial: StatusResponse = {
      mode: 'day2',
      configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true },
    };
    const completed = deriveCompletedSteps(partial);
    expect([completed[1], completed[2], completed[3], completed[4], completed[5]]).toEqual([true, true, true, false, false]);
    expect(computeInitialStep(partial, null)).toBe(4);
    expect(computeInitialStep(partial, 2)).toBe(2);

    const firstBootFunnel: StatusResponse = {
      mode: 'first_boot',
      mode_info: FIRST_BOOT_INFO,
      configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, ANTIGRAVITY_OAUTH_TOKEN: true },
    };
    const fbDone = deriveCompletedSteps(firstBootFunnel);
    expect([fbDone[4], fbDone[5], fbDone[8]]).toEqual([true, false, true]);
    expect(computeInitialStep(firstBootFunnel, null)).toBe(5);

    // Skipping Funnel persists flag and advances initial step past Step 5 to Step 6.
    useWizardStore.getState().markFunnelSkipped();
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBe('1');
    expect(computeInitialStep(firstBootFunnel, null)).toBe(6);

    window.localStorage.clear();
    const cases: Array<[StatusResponse, number, boolean?]> = [
      [{ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, ANTIGRAVITY_OAUTH_TOKEN: true } }, 6],
      [{ mode: 'first_boot', mode_info: FIRST_BOOT_INFO, configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true, TAILSCALE_AUTHKEY: true } }, 6, true],
      [{ mode: 'first_boot', mode_info: FIRST_BOOT_INFO, configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true, CLOUDFLARED_TUNNEL_TOKEN: true } }, 6, true],
      [{ mode: 'first_boot', mode_info: FIRST_BOOT_INFO, configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true, GOOGLE_OAUTH_CLIENT_SECRET: true } }, 8],
      [{ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true, GOOGLE_OAUTH_CLIENT_SECRET: true } }, 8],
      [{ mode: 'day2', configured_keys: { GITHUB_APP_PRIVATE_KEY: true } }, 2],
      [{ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true } }, 6],
      [{ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true } }, 4],
    ];
    for (const [status, expectedStep, step5Done] of cases) {
      if (step5Done !== undefined) expect(deriveCompletedSteps(status)[5]).toBe(step5Done);
      expect(computeInitialStep(status, null)).toBe(expectedStep);
    }
  });

  it('hydrates from server status, updates assistant name/avatar, and syncs ?step=N', async () => {
    setMockFetch(async () =>
      jsonResponse({
        mode: 'first_boot',
        configured_keys: { DISCORD_BOT_TOKEN: true },
        discord_bot: { id: '1', username: 'nova', suggested_name: 'Nova', avatar_url: 'https://cdn.example/nova.png' },
      }),
    );

    await useWizardStore.getState().hydrate();
    const state = useWizardStore.getState();
    expect(state.view.kind).toBe('ready');
    expect(state.assistantName).toBe('Nova');
    expect(state.avatarUrl).toBe('https://cdn.example/nova.png');
    expect(state.currentStep).toBe(3);
    expect(window.location.search).toBe('?step=3');
  });

  it('switches to error view on API failure and supports UI actions', async () => {
    setMockFetch(async () => new Response('boom', { status: 502 }));
    await useWizardStore.getState().hydrate({ respectQueryStep: false });
    expect(useWizardStore.getState().view).toEqual({ kind: 'error', message: 'boom' });

    setMockFetch(async () => { throw 'string-error'; });
    await useWizardStore.getState().hydrate();
    expect(useWizardStore.getState().view).toEqual({ kind: 'error', message: 'Unable to reach Setup Wizard API' });

    const s = useWizardStore.getState();
    s.setAssistantName('Suletta');
    expect(useWizardStore.getState().assistantName).toBe('Suletta');
    s.setAssistantName('   ');
    expect(useWizardStore.getState().assistantName).toBe('Aerial');
    s.setAvatarUrl('https://cdn.example/s.png');
    expect(useWizardStore.getState().avatarUrl).toBe('https://cdn.example/s.png');
    s.setAvatarUrl(null);
    expect(useWizardStore.getState().avatarUrl).toBeNull();
    s.setTimezone('America/New_York');
    expect(useWizardStore.getState().timezone).toBe('America/New_York');
    expect(window.localStorage.getItem('aerial-setup-timezone')).toBe('America/New_York');
    s.setTimezone('   ');
    expect(useWizardStore.getState().timezone).toBe('   ');

    s.setDiscordChannelId('123456789');
    expect(useWizardStore.getState().discordChannelId).toBe('123456789');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe('123456789');
    s.setDiscordChannelName('suletta-dev');
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('suletta-dev');
    // Same trimmed ID keeps resolved name; different trimmed ID clears it.
    s.setDiscordChannelId(' 123456789 ');
    expect(useWizardStore.getState().discordChannelName).toBe('suletta-dev');
    s.setDiscordChannelId('987654321');
    expect(useWizardStore.getState().discordChannelName).toBe('');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBeNull();
    s.setDiscordChannelName('   ');
    expect(useWizardStore.getState().discordChannelName).toBe('');
    s.setDiscordChannelId('   ');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBeNull();

    s.setSelectedAddons(['google', 'bluesky']);
    expect(useWizardStore.getState().selectedAddons).toEqual(['google', 'bluesky']);
    s.setBanner({ variant: 'info', message: 'Heads up' });
    expect(useWizardStore.getState().banner?.message).toBe('Heads up');
  });

  it('best-effort resolves discordChannelName on hydrate when Discord is configured', async () => {
    useWizardStore.setState({ discordChannelId: '123456789012345678', discordChannelName: '' });
    setMockFetch(async (input) =>
      String(input).endsWith('/status')
        ? jsonResponse({ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true } })
        : jsonResponse({ id: '123456789012345678', name: 'aerial-dev', guild_name: 'Home' }),
    );

    await useWizardStore.getState().hydrate();
    await vi.waitFor(() => expect(useWizardStore.getState().discordChannelName).toBe('aerial-dev'));
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('aerial-dev');
  });

  it.each<
    [string, { id: string; name: string }, Record<string, string>, { id: string; name: string; storedId?: string; storedName?: string }]
  >([
    [
      'hydrates from status.discord_channel when localStorage is empty',
      { id: '', name: '' },
      { id: '123456789012345678', name: '#aerial-dev', guild_id: '987654321098765432', guild_name: 'Home' },
      { id: '123456789012345678', name: 'aerial-dev', storedId: '123456789012345678', storedName: 'aerial-dev' },
    ],
    [
      'preserves existing local discordChannelId over status.discord_channel',
      { id: '999999999999999999', name: 'custom-channel' },
      { id: '123456789012345678', name: 'aerial-dev' },
      { id: '999999999999999999', name: 'custom-channel' },
    ],
    [
      'ignores blank status.discord_channel id and name',
      { id: '', name: '' },
      { id: '   ', name: '   ' },
      { id: '', name: '' },
    ],
    [
      'accepts valid id with blank name',
      { id: '', name: '' },
      { id: '123456789012345678', name: '   ' },
      { id: '123456789012345678', name: '' },
    ],
  ])('hydrate discord_channel: %s', async (_label, initial, serverChannel, expected) => {
    useWizardStore.setState({ discordChannelId: initial.id, discordChannelName: initial.name });
    const fetchMock = setMockFetch(async () =>
      jsonResponse({ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true }, discord_channel: serverChannel }),
    );

    await useWizardStore.getState().hydrate();
    const state = useWizardStore.getState();
    expect(state.discordChannelId).toBe(expected.id);
    expect(state.discordChannelName).toBe(expected.name);
    if (expected.storedId) {
      expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe(expected.storedId);
      expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe(expected.storedName);
      expect(fetchMock).toHaveBeenCalledTimes(1);
    }
  });

  it('refreshStatus updates status and missing channel info without changing view or currentStep', async () => {
    useWizardStore.setState({ view: { kind: 'ready' }, currentStep: 8, discordChannelId: '', discordChannelName: '' });
    setMockFetch(async () =>
      jsonResponse({
        mode: 'day2',
        mode_info: { mode: 'day2', has_git_repository: true },
        cluster: {
          all_ready: true,
          components: [{ name: 'eri', namespace: 'default', present: true, ready: true, ready_replicas: 1, desired_replicas: 1 }],
        },
        funnel_fqdn: 'aerial.tailnet.ts.net',
        configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true, GEMINI_HARNESS_API_KEY: true, TAILSCALE_AUTHKEY: true },
        discord_channel: { id: '555666777888999000', name: '#aerial-ops', guild_id: '111222333444555666' },
      }),
    );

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
    useWizardStore.setState({ view: { kind: 'ready' }, currentStep: 8 });
    setMockFetch(async () => new Response('boom', { status: 500 }));
    await expect(useWizardStore.getState().refreshStatus()).resolves.toBeUndefined();
    expect(useWizardStore.getState().view).toEqual({ kind: 'ready' });
    expect(useWizardStore.getState().currentStep).toBe(8);
  });

  it('refreshStatus preserves omitted Bluesky/Twilio keys and honors explicit false values', async () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: { BSKY_MAIN_APP_PASSWORD: true, TWILIO_AUTH_TOKEN: true, HA_TOKEN: true } },
    });

    setMockFetch(async () => jsonResponse({ mode: 'day2', configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true } }));
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys).toEqual({
      GOOGLE_OAUTH_CLIENT_SECRET: true, BSKY_MAIN_APP_PASSWORD: true, TWILIO_AUTH_TOKEN: true,
    });

    setMockFetch(async () => jsonResponse({ mode: 'day2', configured_keys: { TWILIO_AUTH_TOKEN: false } }));
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys?.['TWILIO_AUTH_TOKEN']).toBe(false);
    expect(useWizardStore.getState().status?.configured_keys?.['BSKY_MAIN_APP_PASSWORD']).toBe(true);

    setMockFetch(async () => jsonResponse({ mode: 'day2' }));
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.configured_keys).toEqual({ BSKY_MAIN_APP_PASSWORD: true });
  });

  it('refreshStatus keeps a newer funnel_fqdn pushed during an in-flight GET and preserves known fqdn when omitted', async () => {
    let resolveStatus!: (res: Response) => void;
    setMockFetch(() => new Promise<Response>((resolve) => { resolveStatus = resolve; }));
    useWizardStore.setState({ status: { mode: 'first_boot' } });

    const pending = useWizardStore.getState().refreshStatus();
    useWizardStore.getState().setFunnelFqdn('live-from-webhook.tail123.ts.net');
    resolveStatus(jsonResponse({ mode: 'first_boot' }));
    await pending;
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('live-from-webhook.tail123.ts.net');

    setMockFetch(async () => jsonResponse({ mode: 'first_boot' }));
    await useWizardStore.getState().refreshStatus();
    expect(useWizardStore.getState().status?.funnel_fqdn).toBe('live-from-webhook.tail123.ts.net');

    setMockFetch(async () => jsonResponse({ mode: 'first_boot', funnel_fqdn: 'next.tail123.ts.net' }));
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

    const cases: Array<[StatusResponse | null, 'tailscale' | 'cloudflared' | null, 'tailscale' | 'cloudflared' | null]> = [
      [null, 'tailscale', null],
      [{ mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true } }, 'cloudflared', 'tailscale'],
      [{ mode: 'day2', configured_keys: { CLOUDFLARED_TUNNEL_TOKEN: true } }, 'tailscale', 'cloudflared'],
      [{ mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true, CLOUDFLARED_TUNNEL_TOKEN: true } }, null, 'cloudflared'],
      [{ mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true, CLOUDFLARED_TUNNEL_TOKEN: true } }, 'tailscale', 'tailscale'],
    ];
    for (const [status, preferred, expected] of cases) {
      expect(resolveActiveWebhookProvider(status, preferred)).toBe(expected);
    }
  });

  it('persists selectedAddons and addonQueueIndex and resets queueIndex when selection changes', () => {
    expect(readStoredSelectedAddons()).toEqual([]);
    expect(readStoredQueueIndex()).toBe(0);

    for (const [raw, expected] of [
      ['not-json', []],
      [JSON.stringify({ not: 'array' }), []],
      [JSON.stringify(['google', 123, '  ', 'x']), ['google', 'x']],
    ] as const) {
      window.localStorage.setItem('aerial-setup-selected-addons', raw);
      expect(readStoredSelectedAddons()).toEqual(expected);
    }

    window.localStorage.setItem('aerial-setup-addon-queue-index', '-3');
    expect(readStoredQueueIndex()).toBe(0);
    window.localStorage.setItem('aerial-setup-addon-queue-index', '2');
    expect(readStoredQueueIndex()).toBe(2);

    useWizardStore.getState().setSelectedAddons(['google', 'x']);
    expect(window.localStorage.getItem('aerial-setup-selected-addons')).toBe(JSON.stringify(['google', 'x']));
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
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('storage disabled'); });
    const setSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('storage disabled'); });
    const removeSpy = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => { throw new Error('storage disabled'); });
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
      useWizardStore.setState({ currentStep: 2, banner: { variant: 'error', message: 'Stale error' } });
      syncStepQueryParam(2);
      pushSpy.mockClear();
      replaceSpy.mockClear();

      useWizardStore.getState().setStep(3);
      expect(useWizardStore.getState().currentStep).toBe(3);
      expect(useWizardStore.getState().banner).toBeNull();
      expect(window.location.search).toBe('?step=3');
      expect(pushSpy).toHaveBeenCalledTimes(1);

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
    const discordOnly = { ...noneDone, 2: true };
    const discordAndRepo = { ...noneDone, 2: true, 3: true };
    const cases: Array<[WizardStepId, typeof noneDone, 'first_boot' | 'day2', WizardStepId | undefined, boolean]> = [
      [1, noneDone, 'first_boot', undefined, true],
      [2, noneDone, 'first_boot', undefined, true],
      [3, noneDone, 'first_boot', undefined, false],
      [4, noneDone, 'first_boot', undefined, false],
      [8, noneDone, 'first_boot', undefined, false],
      [8, noneDone, 'day2', undefined, true],
      [4, noneDone, 'day2', undefined, true],
      [3, discordOnly, 'first_boot', undefined, true],
      [4, discordOnly, 'first_boot', undefined, false],
      [4, discordAndRepo, 'first_boot', undefined, true],
      [8, discordAndRepo, 'first_boot', undefined, true],
      [6, { ...noneDone, 6: true }, 'first_boot', undefined, true],
      [5, noneDone, 'first_boot', 5, true],
    ];
    for (const [target, completed, mode, current, expected] of cases) {
      expect(canNavigateToStep(target, completed, mode, current)).toBe(expected);
    }
  });

  it('setDiscordChannel syncs guild_id and channel metadata into status.discord_channel and localStorage', () => {
    useWizardStore.getState().setDiscordChannel({
      id: '123456789012345678', name: '#aerial-dev', guild_id: '987654321098765432', guild_name: 'Asticassia',
    });
    const state = useWizardStore.getState();
    expect(state.discordChannelId).toBe('123456789012345678');
    expect(state.discordChannelName).toBe('aerial-dev');
    expect(state.status?.discord_channel).toEqual({
      id: '123456789012345678', name: 'aerial-dev', guild_id: '987654321098765432', guild_name: 'Asticassia',
    });
    expect(window.localStorage.getItem('aerial-setup-discord-channel-id')).toBe('123456789012345678');
    expect(window.localStorage.getItem('aerial-setup-discord-channel-name')).toBe('aerial-dev');

    useWizardStore.getState().setDiscordChannel({ id: '   ', name: '   ' });
    expect(useWizardStore.getState().status?.discord_channel).toEqual({ id: '', name: '' });
  });

  it('persists and reads savedAddons safely from localStorage', () => {
    expect(readStoredSavedAddons()).toEqual({});
    for (const [raw, expected] of [
      ['not-json', {}],
      [JSON.stringify(['not', 'object']), {}],
      [JSON.stringify({ google: true, skipped: false, '   ': true }), { google: true }],
    ] as const) {
      window.localStorage.setItem('aerial-setup-saved-addons', raw);
      expect(readStoredSavedAddons()).toEqual(expected);
    }

    useWizardStore.getState().markAddonSaved('   ');
    useWizardStore.getState().markAddonSaved('google');
    useWizardStore.getState().markAddonSaved('cloudflare');
    expect(useWizardStore.getState().savedAddons).toEqual({ google: true, cloudflare: true });
    expect(readStoredSavedAddons()).toEqual({ google: true, cloudflare: true });
  });

  it.each([
    ['cluster_id changes', 'cluster-old', 'cluster-new'],
    ['aerial-setup-cluster-id is absent', null, 'cluster-fresh'],
  ])('clears aerial-setup-* localStorage and preserves aerial-theme when %s', async (_label, priorCluster, nextCluster) => {
    if (priorCluster) window.localStorage.setItem('aerial-setup-cluster-id', priorCluster);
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
    useWizardStore.getState().setAddonDraft('twilio', {
      accountSid: 'AC123', fromNumber: '+15551234567', webhookBaseUrl: 'https://voice.example.com', smsAllowlist: '+15559998888',
    });

    const client = {
      getStatus: vi.fn().mockResolvedValue({ mode: 'first_boot', cluster_id: nextCluster, infisical_ready: false, configured_keys: {} }),
    } as unknown as SetupApiClient;
    useWizardStore.getState().setApiClient(client);
    await useWizardStore.getState().hydrate({ respectQueryStep: false });

    const state = useWizardStore.getState();
    expect(window.localStorage.getItem('aerial-setup-cluster-id')).toBe(nextCluster);
    for (const key of [
      'aerial-setup-assistant-name',
      'aerial-setup-funnel-skipped',
      'aerial-setup-discord-channel-id',
      'aerial-setup-addon-drafts',
    ]) {
      expect(window.localStorage.getItem(key)).toBeNull();
    }
    expect(window.localStorage.getItem('aerial-theme')).toBe('light');
    expect(state.assistantName).toBe('Aerial');
    expect(state.avatarUrl).toBeNull();
    expect(state.discordChannelId).toBe('');
    expect(state.discordChannelName).toBe('');
    expect(state.selectedAddons).toEqual([]);
    expect(state.addonQueueIndex).toBe(0);
    expect(state.savedAddons).toEqual({});
    expect(state.addonDrafts).toEqual({});
  });

  it('persists non-secret addon drafts to localStorage and falls back cleanly on malformed JSON', () => {
    expect(readStoredAddonDrafts()).toEqual({});
    useWizardStore.getState().setAddonDraft('google', {
      clientId: 'cid-123.apps.googleusercontent.com', primaryEmail: 'owner@example.com', assistantEmail: 'bot@example.com', enableGmail: true, enableCalendar: false,
    });
    useWizardStore.getState().setAddonDraft('bluesky', {
      accounts: [{ id: 1, alias: 'main', handle: 'aerial.bsky.social', requireApproval: true, watchEvents: true }],
    });
    expect(window.localStorage.getItem('aerial-setup-addon-drafts')).toBeTruthy();
    expect(readStoredAddonDrafts()).toEqual({
      google: { clientId: 'cid-123.apps.googleusercontent.com', primaryEmail: 'owner@example.com', assistantEmail: 'bot@example.com', enableGmail: true, enableCalendar: false },
      bluesky: { accounts: [{ id: 1, alias: 'main', handle: 'aerial.bsky.social', requireApproval: true, watchEvents: true }] },
    });

    for (const bad of ['{not-json', '["invalid"]']) {
      window.localStorage.setItem('aerial-setup-addon-drafts', bad);
      expect(readStoredAddonDrafts()).toEqual({});
    }

    // Unknown secret keys and invalid account entries are stripped by the parser.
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
          accounts: ['not-an-object', { id: 0, alias: 'bad' }, { id: 2, alias: 'main', scopes: 'tweet.read', watchEvents: false }],
        },
        twilio: { accountSid: 'AC123', fromNumber: '+15551234567', webhookBaseUrl: 'https://voice.example.com', smsAllowlist: '+15559998888' },
      }),
    );
    expect(readStoredAddonDrafts()).toEqual({
      google: { clientId: '', primaryEmail: '', assistantEmail: '', enableGmail: true, enableCalendar: true },
      bluesky: { accounts: [{ id: 1, alias: 'main', handle: 'a.bsky.social', requireApproval: false, watchEvents: true }] },
      x: { clientId: 'x-cid', callbackBaseUrl: 'https://x.example.com', accounts: [{ id: 2, alias: 'main', scopes: 'tweet.read', watchEvents: false }] },
      twilio: { accountSid: 'AC123', fromNumber: '+15551234567', webhookBaseUrl: 'https://voice.example.com', smsAllowlist: '+15559998888' },
    });

    useWizardStore.getState().setAddonDraft('google', undefined);
    useWizardStore.getState().setAddonDraft('bluesky', undefined);
    expect(window.localStorage.getItem('aerial-setup-addon-drafts')).toBeNull();
  });

  it('tracks navigationDirection on forward, backward, and same-step transitions', () => {
    useWizardStore.setState({ currentStep: 1, navigationDirection: 'forward' });
    for (const [step, direction] of [[4, 'forward'], [2, 'backward'], [2, 'backward'], [5, 'forward']] as const) {
      useWizardStore.getState().setStep(step);
      expect(useWizardStore.getState().currentStep).toBe(step);
      expect(useWizardStore.getState().navigationDirection).toBe(direction);
    }
  });

  it('opens hub on day2 hydrate without ?step and supports openStepFromHub and openHub', async () => {
    setMockFetch(async () =>
      jsonResponse({ mode: 'day2', configured_keys: { DISCORD_BOT_TOKEN: true, GITHUB_APP_PRIVATE_KEY: true } }),
    );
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

    window.history.replaceState(null, '', '/setup/?step=3');
    await useWizardStore.getState().hydrate({ respectQueryStep: true });
    expect(useWizardStore.getState().activeView).toBe('step');
    expect(useWizardStore.getState().currentStep).toBe(3);
    expect(window.location.search).toBe('?step=3');
  });
});
