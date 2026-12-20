import { describe, expect, it, vi } from 'vitest';
import { ApiError, createApiClient } from './client';
import {
  parseAddonsResponse,
  parseBootstrapResponse,
  parseCLILoginSession,
  parseClusterHeartbeatResponse,
  parseConfigureAddonResponse,
  parseDiscordBotIdentity,
  parseDiscordChannelInfo,
  parseDiscordChannelsResponse,
  parseEngineAuthResponse,
  parseEngineModelResponse,
  parseEnginesResponse,
  parseGitHubInstallationsResponse,
  parseGoogleAuthStartResponse,
  parseIdentityResponse,
  parseMorningBriefResponse,
  parseProactiveRoutinesResponse,
  parseStatusResponse,
  parseTestTurnResponse,
  parseWebhookSyncStatusResponse,
  parseWeekAheadResponse,
} from './schemas';

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

describe('createApiClient', () => {
  it('sends relative URLs and X-Aerial-Setup on non-GET', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        mode: 'day2',
        mode_info: { mode: 'day2', has_git_repository: true, config_repo_url: 'https://github.com/a/b', infisical_project_slug: 'proj' },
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
            {
              name: 'eri-restate',
              namespace: 'default',
              present: true,
              ready: true,
              ready_replicas: 1,
              desired_replicas: 1,
            },
            {
              name: 'restate-green',
              namespace: 'restate-green',
              present: true,
              ready: true,
              ready_replicas: 1,
              desired_replicas: 1,
            },
          ],
        },
        configured_keys: { DISCORD_BOT_TOKEN: true, IGNORED: 'not-bool' },
        discord_bot: {
          id: '123',
          username: 'aerial',
          global_name: 'Aerial',
          suggested_name: 'Aerial',
          avatar_url: 'https://cdn.example/a.png',
          invite_url: 'https://discord.com/invite',
          message_content_intent: true,
        },
        oauth_status: { ok: true },
        oauth_status_error: 'none',
        google_oauth_connected: true,
      }),
    );

    const client = createApiClient({
      fetchImpl: fetchMock,
    });

    const status = await client.getStatus();
    expect(status.mode).toBe('day2');
    expect(status.cluster).toEqual({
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
        {
          name: 'eri-restate',
          namespace: 'default',
          present: true,
          ready: true,
          ready_replicas: 1,
          desired_replicas: 1,
        },
        {
          name: 'restate-green',
          namespace: 'restate-green',
          present: true,
          ready: true,
          ready_replicas: 1,
          desired_replicas: 1,
        },
      ],
    });
    expect(status.discord_bot?.username).toBe('aerial');
    expect(status.google_oauth_connected).toBe(true);
    expect(fetchMock).toHaveBeenCalledWith(
      './api/status',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({
          Accept: 'application/json',
        }),
      }),
    );
    const getInit = fetchMock.mock.calls[0]?.[1];
    expect((getInit?.headers as Record<string, string>)['X-Aerial-Setup']).toBeUndefined();
    expect((getInit?.headers as Record<string, string>)['X-Aerial-Setup-Token']).toBeUndefined();
  });

  it('handles plain-text 401 and 403 error bodies without crashing on JSON.parse', async () => {
    const fetch401 = vi.fn<typeof fetch>(async () =>
      new Response('unauthorized\n', {
        status: 401,
        headers: { 'Content-Type': 'text/plain' },
      }),
    );
    const client401 = createApiClient({ fetchImpl: fetch401 });
    await expect(client401.getStatus()).rejects.toThrow(ApiError);

    const fetch403 = vi.fn<typeof fetch>(async () =>
      new Response('forbidden: origin mismatch', {
        status: 403,
        headers: { 'Content-Type': 'text/plain' },
      }),
    );
    const client403 = createApiClient({ fetchImpl: fetch403 });
    await expect(client403.getStatus()).rejects.toThrow(ApiError);

    const fetchJsonErr = vi.fn<typeof fetch>(async () =>
      jsonResponse({ error: 'bad request detail' }, 400),
    );
    const clientJsonErr = createApiClient({ fetchImpl: fetchJsonErr });
    await expect(clientJsonErr.getStatus()).rejects.toThrow('bad request detail');

    const fetchEmptyErr = vi.fn<typeof fetch>(async () => new Response('', { status: 500 }));
    const clientEmptyErr = createApiClient({ fetchImpl: fetchEmptyErr });
    await expect(clientEmptyErr.getStatus()).rejects.toThrow('HTTP 500');

    const fetchBadManifest = vi.fn<typeof fetch>(async () => jsonResponse('not-an-object', 200));
    const clientBadManifest = createApiClient({ fetchImpl: fetchBadManifest });
    await expect(
      clientBadManifest.createGitHubManifest({
        name: 'a',
        url: 'https://a',
        redirect_url: 'https://a/cb',
        setup_url: 'https://a/scb',
        public: false,
      }),
    ).rejects.toThrow('Invalid GitHub manifest response');
  });

  it('covers all setup-wizard endpoints and response parsers', async () => {
    const responses: Response[] = [
      jsonResponse({ id: '1', username: 'bot' }),
      jsonResponse({ id: '123456789012345678', name: 'suletta-dev', guild_id: '987654321098765432', guild_name: 'My Server' }),
      jsonResponse({ name: 'aerial-app' }, 200, { 'X-Aerial-Manifest-State': 'state-xyz' }),
      jsonResponse({
        configured: true,
        app_id: 42,
        install_url: 'https://github.com/apps/aerial/installations/new',
        installation_id: 99,
        installations: [null, { account: 'missing-id' }, { id: 99, account: 'owner', account_type: 'User' }],
        repos: [
          null,
          { owner: '', name: '' },
          { owner: 'owner', name: 'aerial-config', full_name: 'owner/aerial-config', clone_url: 'https://github.com/owner/aerial-config.git', private: true },
        ],
        template_create_url: 'https://github.com/template',
      }),
      jsonResponse({
        bootstrapped: true,
        overrides_patched: true,
        overrides_warning: '',
        direct_commit: true,
        overrides_pr_included: false,
        pr_skipped: false,
        identity_rule_rendered: true,
        identity_pr: { number: 1, url: 'https://github.com/owner/repo/pull/1', branch: 'setup/bootstrap', direct_commit: true },
        cluster_heartbeat_status: 'provisioned',
      }),
      jsonResponse({ path: 'rules/common/01-identity.md', content: '# Aerial', pr: { number: 2 }, pr_skipped: false }),
      jsonResponse({
        engines: [
          null,
          { display_name: 'missing-id' },
          {
            id: 'gemini',
            display_name: 'Gemini',
            auth_modes: ['api_key', 'oauth'],
            default_model: 'gemini-2.5-pro',
            models: [
              null,
              { display_name: 'missing-id' },
              { id: 'gemini-2.5-pro', display_name: 'Gemini 2.5 Pro' },
              { id: 'gemini-2.5-flash' },
              'gemini-2.0-flash',
              '',
            ],
            secret_keys: ['GEMINI_HARNESS_API_KEY'],
          },
        ],
      }),
      jsonResponse({ engine: 'gemini', model: 'gemini-2.5-pro', stored_keys: ['GEMINI_HARNESS_API_KEY'], patch_needed: true, storage: 'infisical', pr: { number: 3 }, pr_skipped: true }),
      jsonResponse({ id: 'sess-1', engine: 'gemini', status: 'pending', needs_code: true, saved: false, auth_url: 'https://auth', user_code: 'ABCD', updated_at: '2026-01-01T00:00:00Z' }),
      jsonResponse({ id: 'sess-1', engine: 'gemini', status: 'running', needs_code: false, saved: false }),
      jsonResponse({ id: 'sess-1', engine: 'gemini', status: 'completed', needs_code: false, saved: true, secret_key: 'GEMINI_HARNESS_API_KEY', storage: 'infisical', pr: { number: 4 }, direct_commit: true }),
      jsonResponse({ id: 'sess-1', engine: 'gemini', status: 'cancelled', needs_code: false, saved: false, error: 'cancelled' }),
      jsonResponse({ addons: [null, { name: 'missing-display' }, { name: 'google', display_name: 'Google Workspace', multi_account: false }] }),
      jsonResponse({ addon: 'google', mcp_servers: ['google'], callback_urls: ['https://cb'], require_approval_tools: ['send_gmail_message'], pr: { number: 5 }, pr_skipped: true, heartbeat_status: 'provisioned', watches_status: 'provisioned' }),
      jsonResponse({ enqueued: true, status: 'accepted', channel_id: 'ch-1', message_id: 'msg-1' }),
      jsonResponse({ cluster_heartbeat_status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
    ];

    let idx = 0;
    const fetchMock = vi.fn<typeof fetch>(async () => {
      const res = responses[idx++];
      if (!res) throw new Error('Unexpected fetch call');
      return res;
    });

    const client = createApiClient({ fetchImpl: fetchMock });

    expect((await client.verifyDiscord('tok')).username).toBe('bot');
    expect(await client.resolveDiscordChannel('123456789012345678')).toEqual({
      id: '123456789012345678',
      name: 'suletta-dev',
      guild_id: '987654321098765432',
      guild_name: 'My Server',
    });
    const manifest = await client.createGitHubManifest({
      name: 'aerial',
      url: 'https://aerial.lan',
      redirect_url: 'https://aerial.lan/api/github/callback',
      setup_url: 'https://aerial.lan/api/github/setup-callback',
      public: false,
    });
    expect(manifest.state).toBe('state-xyz');
    expect((await client.getGitHubInstallations(99)).repos).toHaveLength(1);
    expect((await client.bootstrap({ config_repo_url: 'https://github.com/owner/aerial-config' })).bootstrapped).toBe(true);
    expect((await client.saveIdentity({ assistant_name: 'Aerial' })).path).toBe('rules/common/01-identity.md');
    const enginesRes = await client.listEngines();
    expect(enginesRes.engines).toHaveLength(1);
    expect(enginesRes.engines[0]?.supports_cli_login).toBe(true);
    expect(enginesRes.engines[0]?.auth_modes).toEqual(['api_key', 'oauth']);
    expect(enginesRes.engines[0]?.models).toEqual([
      { id: 'gemini-2.5-pro', display_name: 'Gemini 2.5 Pro' },
      { id: 'gemini-2.5-flash', display_name: 'gemini-2.5-flash' },
      { id: 'gemini-2.0-flash', display_name: 'gemini-2.0-flash' },
    ]);
    expect((await client.saveEngineAuth({ engine: 'gemini', secrets: { GEMINI_HARNESS_API_KEY: 'k' } })).storage).toBe('infisical');
    expect((await client.startCLILogin({ engine: 'gemini' })).id).toBe('sess-1');
    expect((await client.getCLILogin('sess-1')).status).toBe('running');
    expect((await client.submitCLILoginCode('sess-1', '1234')).saved).toBe(true);
    expect((await client.cancelCLILogin('sess-1')).status).toBe('cancelled');
    expect((await client.listAddons()).addons).toHaveLength(1);
    expect((await client.configureAddon('google', { enable_gmail: true })).addon).toBe('google');
    expect((await client.runTestTurn('ch-1')).enqueued).toBe(true);
    expect((await client.provisionClusterHeartbeat('ch-1', 'America/Los_Angeles')).cluster_heartbeat_status).toBe('provisioned');
    expect((await client.provisionMorningBrief('ch-1', 'America/Los_Angeles', 'Aerial')).status).toBe('provisioned');
    expect((await client.provisionWeekAhead('ch-1', 'America/Los_Angeles')).status).toBe('provisioned');
    expect((await client.provisionProactiveRoutines('ch-1', 'America/Los_Angeles')).status).toBe('provisioned');
  });

  it('handles optional arguments in client methods', async () => {
    const responses: Response[] = [
      jsonResponse({ configured: false, installations: [], repos: [], template_create_url: '' }),
      jsonResponse({ cluster_heartbeat_status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
      jsonResponse({ status: 'provisioned' }),
      jsonResponse({ name: 'app' }),
    ];
    let idx = 0;
    const client = createApiClient({
      fetchImpl: vi.fn<typeof fetch>(async () => responses[idx++]!),
    });
    expect((await client.getGitHubInstallations()).configured).toBe(false);
    expect((await client.provisionClusterHeartbeat('ch-1')).cluster_heartbeat_status).toBe('provisioned');
    expect((await client.provisionMorningBrief('ch-1')).status).toBe('provisioned');
    expect((await client.provisionWeekAhead('ch-1')).status).toBe('provisioned');
    expect((await client.provisionProactiveRoutines('ch-1')).status).toBe('provisioned');
    expect(
      (
        await client.createGitHubManifest({
          name: 'a',
          url: 'https://a',
          redirect_url: 'https://a/cb',
          setup_url: 'https://a/scb',
          public: false,
        })
      ).state,
    ).toBe('');
  });

  it('rejects malformed payloads in all schema parsers', () => {
    expect(() => parseDiscordBotIdentity(null)).toThrow();
    expect(() => parseDiscordBotIdentity({})).toThrow();
    expect(() => parseDiscordChannelInfo(null)).toThrow();
    expect(() => parseDiscordChannelInfo({})).toThrow();
    expect(() => parseStatusResponse(null)).toThrow();
    expect(() => parseGitHubInstallationsResponse(null)).toThrow();
    expect(() => parseBootstrapResponse(null)).toThrow();
    expect(() => parseIdentityResponse(null)).toThrow();
    expect(() => parseIdentityResponse({})).toThrow();
    expect(() => parseEnginesResponse(null)).toThrow();
    expect(() => parseEngineAuthResponse(null)).toThrow();
    expect(() => parseEngineAuthResponse({})).toThrow();
    expect(() => parseCLILoginSession(null)).toThrow();
    expect(() => parseCLILoginSession({})).toThrow();
    expect(() => parseAddonsResponse(null)).toThrow();
    expect(() => parseConfigureAddonResponse(null)).toThrow();
    expect(() => parseConfigureAddonResponse({})).toThrow();
    expect(() => parseTestTurnResponse(null)).toThrow();
    expect(() => parseTestTurnResponse({})).toThrow();
    expect(() => parseClusterHeartbeatResponse(null)).toThrow();
    expect(() => parseClusterHeartbeatResponse({})).toThrow();
    expect(() => parseMorningBriefResponse(null)).toThrow();
    expect(() => parseMorningBriefResponse({})).toThrow();
    expect(() => parseWeekAheadResponse(null)).toThrow();
    expect(() => parseWeekAheadResponse({})).toThrow();
    expect(() => parseProactiveRoutinesResponse(null)).toThrow();
    expect(() => parseProactiveRoutinesResponse({})).toThrow();
    expect(() => parseWebhookSyncStatusResponse(null)).toThrow();
    expect(() => parseWebhookSyncStatusResponse({})).toThrow();
    expect(() => parseWebhookSyncStatusResponse({ status: 'unknown' })).toThrow();
  });

  it('parses minimal valid payloads with all optional fields omitted', () => {
    expect(parseDiscordBotIdentity({ id: '1', username: 'u' })).toEqual({ id: '1', username: 'u' });
    expect(parseDiscordChannelInfo({ id: '123456789012345678', name: 'general' })).toEqual({
      id: '123456789012345678',
      name: 'general',
    });
    expect(parseStatusResponse({ mode: 'first_boot', mode_info: { mode: 'first_boot' }, cluster: {} })).toEqual({
      mode: 'first_boot',
      mode_info: { mode: 'first_boot' },
      cluster: { all_ready: false, components: [] },
    });
    expect(
      parseStatusResponse({
        mode: 'first_boot',
        cluster: {
          all_ready: false,
          components: [
            null,
            { name: 'incomplete' },
            {
              name: 'haro',
              namespace: 'default',
              present: true,
              ready: false,
              ready_replicas: 0,
              desired_replicas: 1,
            },
          ],
        },
      }).cluster,
    ).toEqual({
      all_ready: false,
      components: [
        {
          name: 'haro',
          namespace: 'default',
          present: true,
          ready: false,
          ready_replicas: 0,
          desired_replicas: 1,
        },
      ],
    });
    expect(parseGitHubInstallationsResponse({ installations: [{ id: 1 }], repos: [{ owner: 'o', name: 'n' }] }).configured).toBe(false);
    expect(parseBootstrapResponse({ identity_pr: {} }).bootstrapped).toBe(false);
    expect(parseIdentityResponse({ path: 'p', content: 'c' })).toEqual({ path: 'p', content: 'c' });
    const minimalEngine = parseEnginesResponse({ engines: [{ id: 'e' }] }).engines[0];
    expect(minimalEngine?.display_name).toBe('e');
    expect(minimalEngine?.supports_cli_login).toBe(false);
    expect(minimalEngine?.auth_modes).toEqual([]);
    expect(minimalEngine?.models).toEqual([]);
    expect(parseEnginesResponse({ engines: [{ id: 'c', supports_cli_login: true }] }).engines[0]?.supports_cli_login).toBe(true);
    expect(parseEnginesResponse({ engines: [{ id: 'codex', auth_modes: ['device_code'] }] }).engines[0]?.supports_cli_login).toBe(true);
    expect(parseEngineAuthResponse({ engine: 'e', storage: 's' }).patch_needed).toBe(false);
    expect(parseCLILoginSession({ id: '1', engine: 'e', status: 'pending' }).saved).toBe(false);
    expect(parseAddonsResponse({ addons: [{ name: 'a', display_name: 'A' }] }).addons[0]?.multi_account).toBe(false);
    expect(parseConfigureAddonResponse({ addon: 'a' }).mcp_servers).toEqual([]);
    expect(parseTestTurnResponse({ status: 'ok', channel_id: 'c' }).enqueued).toBe(false);
    expect(parseClusterHeartbeatResponse({ cluster_heartbeat_status: 'ok' }).cluster_heartbeat_status).toBe('ok');
    expect(parseMorningBriefResponse({ status: 'ok' }).status).toBe('ok');
    expect(parseProactiveRoutinesResponse({ status: 'ok' }).status).toBe('ok');
    expect(parseWebhookSyncStatusResponse({ status: 'waiting_for_funnel' })).toEqual({
      status: 'waiting_for_funnel',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
    });
    expect(
      parseWebhookSyncStatusResponse({
        status: 'funnel_error',
        funnel_error_code: 'invalid_auth_key',
        funnel_error: 'Tailscale rejected the auth key.',
      }),
    ).toEqual({
      status: 'funnel_error',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
      funnel_error_code: 'invalid_auth_key',
      funnel_error: 'Tailscale rejected the auth key.',
    });
    expect(
      parseConfigureAddonResponse({
        addon: 'tailscale-funnel',
        pr: { number: 12, html_url: 'https://github.com/acme/aerial-config/pull/12', branch: 'addon/funnel' },
      }).pr,
    ).toEqual({
      number: 12,
      html_url: 'https://github.com/acme/aerial-config/pull/12',
      branch: 'addon/funnel',
    });
  });

  it('calls GET /webhooks/status and POST /webhooks/sync with X-Aerial-Setup', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(
        jsonResponse({
          status: 'wired',
          funnel_ready: true,
          funnel_fqdn: 'aerial-edge.tail1234.ts.net',
          webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
          github_wired: true,
          github_events_configured: true,
          synapse_sync_pending: true,
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          status: 'wired',
          funnel_ready: true,
          webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
          github_wired: true,
          github_events_configured: false,
          github_app_settings_url: 'https://github.com/settings/apps/aerial',
        }),
      );

    const client = createApiClient({ fetchImpl: fetchMock });

    const status = await client.getWebhookStatus();
    expect(status.status).toBe('wired');
    expect(status.synapse_sync_pending).toBe(true);
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      './api/webhooks/status',
      expect.objectContaining({ method: 'GET' }),
    );

    const syncRes = await client.syncWebhooks();
    expect(syncRes.status).toBe('wired');
    expect(syncRes.github_events_configured).toBe(false);
    expect(syncRes.github_app_settings_url).toBe('https://github.com/settings/apps/aerial');
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      './api/webhooks/sync',
      expect.objectContaining({
        method: 'POST',
        body: '{}',
        headers: expect.objectContaining({ 'X-Aerial-Setup': '1' }),
      }),
    );
  });

  it('calls GET /discord/channels and parses DiscordChannelsResponse', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        channels: [
          {
            id: '100000000000000001',
            name: 'general',
            guild_id: 'g1',
            guild_name: 'Asticassia',
          },
        ],
      }),
    );
    const client = createApiClient({ fetchImpl: fetchMock });
    const res = await client.listDiscordChannels();
    expect(res.channels).toEqual([
      {
        id: '100000000000000001',
        name: 'general',
        guild_id: 'g1',
        guild_name: 'Asticassia',
      },
    ]);
    expect(fetchMock).toHaveBeenCalledWith(
      './api/discord/channels',
      expect.objectContaining({ method: 'GET' }),
    );
    expect(() => parseDiscordChannelsResponse(null)).toThrow('Invalid Discord channels response');
    expect(() => parseDiscordChannelsResponse({ channels: 'bad' })).toThrow('Invalid Discord channels response');
  });

  it('calls POST /engines/model and parses EngineModelResponse', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        engine: 'claude',
        model: 'claude-opus-4-6',
        pr_skipped: true,
      }),
    );
    const client = createApiClient({ fetchImpl: fetchMock });
    const res = await client.saveEngineModel({ engine: 'claude', model: 'claude-opus-4-6' });
    expect(res).toEqual({
      engine: 'claude',
      model: 'claude-opus-4-6',
      pr_skipped: true,
    });
    expect(fetchMock).toHaveBeenCalledWith(
      './api/engines/model',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ 'X-Aerial-Setup': '1' }),
      }),
    );
    expect(() => parseEngineModelResponse(null)).toThrow('Invalid engine model response');
    expect(() => parseEngineModelResponse({})).toThrow('Engine model response missing engine or model');
    expect(parseEngineModelResponse({ engine: 'claude', model: 'm', pr: { number: 7 } }).pr?.number).toBe(7);
  });

  it('parses optional funnel_stage and funnel_stage_message on WebhookSyncStatusResponse', () => {
    const parsed = parseWebhookSyncStatusResponse({
      status: 'waiting_for_funnel',
      funnel_ready: false,
      github_wired: false,
      github_events_configured: false,
      funnel_stage: 'provisioning_cert',
      funnel_stage_message: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
    });
    expect(parsed.funnel_stage).toBe('provisioning_cert');
    expect(parsed.funnel_stage_message).toBe(
      "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
    );
  });

  it('calls POST /addons/google/auth-start with X-Aerial-Setup and parses GoogleAuthStartResponse', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({
        auth_url: 'https://accounts.google.com/o/oauth2/auth?state=abc',
        message: 'Open this URL to authorize Google Workspace',
      }),
    );

    const client = createApiClient({ fetchImpl: fetchMock });
    const res = await client.startGoogleAuth('user@example.com');
    expect(res).toEqual({
      auth_url: 'https://accounts.google.com/o/oauth2/auth?state=abc',
      message: 'Open this URL to authorize Google Workspace',
    });
    expect(fetchMock).toHaveBeenCalledWith(
      './api/addons/google/auth-start',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'user@example.com' }),
        headers: expect.objectContaining({
          'X-Aerial-Setup': '1',
          'Content-Type': 'application/json',
        }),
      }),
    );

    expect(parseGoogleAuthStartResponse({ auth_url: 'https://accounts.google.com/auth' })).toEqual({
      auth_url: 'https://accounts.google.com/auth',
    });
    expect(() => parseGoogleAuthStartResponse(null)).toThrow('Invalid Google auth start response');
    expect(() => parseGoogleAuthStartResponse({})).toThrow('Google auth start response missing auth_url');
  });

  it('calls POST /addons/prepull with X-Aerial-Setup and addons payload', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ triggered: ['google'] }),
    );
    const client = createApiClient({ fetchImpl: fetchMock });
    await client.prepullAddons(['google']);
    expect(fetchMock).toHaveBeenCalledWith(
      './api/addons/prepull',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ addons: ['google'] }),
        headers: expect.objectContaining({
          'X-Aerial-Setup': '1',
          'Content-Type': 'application/json',
        }),
      }),
    );
  });

  it('calls POST /discord/channel/{id} with X-Aerial-Setup and omits confirm_replace unless requested', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse({ id: '1', username: 'bot-a' }))
      .mockResolvedValueOnce(jsonResponse({ id: '2', username: 'bot-b' }))
      .mockResolvedValueOnce(jsonResponse({ id: '100000000000000001', name: 'general' }));
    const client = createApiClient({ fetchImpl: fetchMock });

    await client.verifyDiscord('tok-a');
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      './api/discord/verify',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ bot_token: 'tok-a' }),
        headers: expect.objectContaining({ 'X-Aerial-Setup': '1' }),
      }),
    );

    await client.verifyDiscord('tok-b', { confirmReplace: true });
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      './api/discord/verify',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ bot_token: 'tok-b', confirm_replace: true }),
        headers: expect.objectContaining({ 'X-Aerial-Setup': '1' }),
      }),
    );

    const saved = await client.saveDiscordChannel('100000000000000001');
    expect(saved).toEqual({ id: '100000000000000001', name: 'general' });
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      './api/discord/channel/100000000000000001',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ 'X-Aerial-Setup': '1' }),
      }),
    );
  });
});
