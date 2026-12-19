import {
  isRecord,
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
  type AddonsResponse,
  type BootstrapRequest,
  type BootstrapResponse,
  type CLILoginSession,
  type CLILoginStartRequest,
  type ClusterHeartbeatResponse,
  type ConfigureAddonRequest,
  type ConfigureAddonResponse,
  type DiscordBotIdentity,
  type DiscordChannelInfo,
  type DiscordChannelsResponse,
  type EngineAuthRequest,
  type EngineAuthResponse,
  type EngineModelRequest,
  type EngineModelResponse,
  type EnginesResponse,
  type GitHubInstallationsResponse,
  type GitHubManifestRequest,
  type GitHubManifestResponse,
  type GoogleAuthStartResponse,
  type IdentityRequest,
  type IdentityResponse,
  type MorningBriefResponse,
  type ProactiveRoutinesResponse,
  type StatusResponse,
  type TestTurnResponse,
  type WebhookSyncStatusResponse,
  type WeekAheadResponse,
} from './schemas';

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

export interface ApiClientOptions {
  baseUrl?: string;
  fetchImpl?: typeof fetch;
}

export interface SetupApiClient {
  getStatus(): Promise<StatusResponse>;
  verifyDiscord(botToken: string, opts?: { confirmReplace?: boolean }): Promise<DiscordBotIdentity>;
  resolveDiscordChannel(channelId: string): Promise<DiscordChannelInfo>;
  saveDiscordChannel(channelId: string): Promise<DiscordChannelInfo>;
  listDiscordChannels(signal?: AbortSignal): Promise<DiscordChannelsResponse>;
  createGitHubManifest(req: GitHubManifestRequest): Promise<GitHubManifestResponse>;
  getGitHubInstallations(installationId?: number): Promise<GitHubInstallationsResponse>;
  bootstrap(req: BootstrapRequest): Promise<BootstrapResponse>;
  saveIdentity(req: IdentityRequest): Promise<IdentityResponse>;
  listEngines(): Promise<EnginesResponse>;
  saveEngineAuth(req: EngineAuthRequest): Promise<EngineAuthResponse>;
  saveEngineModel(req: EngineModelRequest): Promise<EngineModelResponse>;
  startCLILogin(req: CLILoginStartRequest): Promise<CLILoginSession>;
  getCLILogin(id: string): Promise<CLILoginSession>;
  submitCLILoginCode(id: string, code: string): Promise<CLILoginSession>;
  cancelCLILogin(id: string): Promise<CLILoginSession>;
  listAddons(): Promise<AddonsResponse>;
  prepullAddons(addons: string[]): Promise<void>;
  configureAddon(name: string, req: ConfigureAddonRequest): Promise<ConfigureAddonResponse>;
  startGoogleAuth(email: string): Promise<GoogleAuthStartResponse>;
  runTestTurn(channelId: string): Promise<TestTurnResponse>;
  provisionClusterHeartbeat(systemChannelId: string, timezone?: string): Promise<ClusterHeartbeatResponse>;
  provisionMorningBrief(channelId: string, timezone?: string, assistantName?: string): Promise<MorningBriefResponse>;
  provisionWeekAhead(channelId: string, timezone?: string): Promise<WeekAheadResponse>;
  provisionProactiveRoutines(channelId: string, timezone?: string): Promise<ProactiveRoutinesResponse>;
  getWebhookStatus(signal?: AbortSignal): Promise<WebhookSyncStatusResponse>;
  syncWebhooks(opts?: { force?: boolean; signal?: AbortSignal }): Promise<WebhookSyncStatusResponse>;
}

async function parseErrorMessage(res: Response): Promise<string> {
  let raw = '';
  try {
    raw = (await res.text()).trim();
  } catch {
    return `HTTP ${res.status}`;
  }
  if (!raw) return `HTTP ${res.status}`;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (isRecord(parsed) && typeof parsed['error'] === 'string' && parsed['error'].trim() !== '') {
      return parsed['error'].trim();
    }
  } catch {
    // Plain-text error body (e.g. guard.go http.Error on 401/403)
  }
  return raw;
}

export function createApiClient(options: ApiClientOptions = {}): SetupApiClient {
  const baseUrl = (options.baseUrl ?? './api').replace(/\/+$/, '');
  const fetchImpl = options.fetchImpl ?? ((input: RequestInfo | URL, init?: RequestInit) => globalThis.fetch(input, init));

  async function requestRaw(
    method: string,
    path: string,
    body?: unknown,
    signal?: AbortSignal,
  ): Promise<{ data: unknown; headers: Headers }> {
    const headers: Record<string, string> = {
      Accept: 'application/json',
    };
    if (method !== 'GET' && method !== 'HEAD') {
      headers['X-Aerial-Setup'] = '1';
    }
    const init: RequestInit = { method, headers };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    if (signal !== undefined) {
      init.signal = signal;
    }

    const res = await fetchImpl(`${baseUrl}${path}`, init);
    if (!res.ok) {
      const msg = await parseErrorMessage(res);
      throw new ApiError(res.status, msg);
    }

    const data: unknown = await res.json();
    return { data, headers: res.headers };
  }

  return {
    async getStatus(): Promise<StatusResponse> {
      const { data } = await requestRaw('GET', '/status');
      return parseStatusResponse(data);
    },

    async verifyDiscord(botToken: string, opts?: { confirmReplace?: boolean }): Promise<DiscordBotIdentity> {
      const payload: { bot_token: string; confirm_replace?: boolean } = { bot_token: botToken };
      if (opts?.confirmReplace) {
        payload.confirm_replace = true;
      }
      const { data } = await requestRaw('POST', '/discord/verify', payload);
      return parseDiscordBotIdentity(data);
    },

    async resolveDiscordChannel(channelId: string): Promise<DiscordChannelInfo> {
      const { data } = await requestRaw('GET', `/discord/channel/${encodeURIComponent(channelId)}`);
      return parseDiscordChannelInfo(data);
    },

    async saveDiscordChannel(channelId: string): Promise<DiscordChannelInfo> {
      const { data } = await requestRaw('POST', `/discord/channel/${encodeURIComponent(channelId)}`);
      return parseDiscordChannelInfo(data);
    },

    async listDiscordChannels(signal?: AbortSignal): Promise<DiscordChannelsResponse> {
      const { data } = await requestRaw('GET', '/discord/channels', undefined, signal);
      return parseDiscordChannelsResponse(data);
    },

    async createGitHubManifest(req: GitHubManifestRequest): Promise<GitHubManifestResponse> {
      const { data, headers } = await requestRaw('POST', '/github/manifest', req);
      if (!isRecord(data)) {
        throw new Error('Invalid GitHub manifest response');
      }
      const state = headers.get('X-Aerial-Manifest-State')?.trim() ?? '';
      return { manifest: data, state };
    },

    async getGitHubInstallations(installationId?: number): Promise<GitHubInstallationsResponse> {
      const query = installationId !== undefined ? `?installation_id=${encodeURIComponent(String(installationId))}` : '';
      const { data } = await requestRaw('GET', `/github/installations${query}`);
      return parseGitHubInstallationsResponse(data);
    },

    async bootstrap(req: BootstrapRequest): Promise<BootstrapResponse> {
      const { data } = await requestRaw('POST', '/bootstrap', req);
      return parseBootstrapResponse(data);
    },

    async saveIdentity(req: IdentityRequest): Promise<IdentityResponse> {
      const { data } = await requestRaw('POST', '/identity', req);
      return parseIdentityResponse(data);
    },

    async listEngines(): Promise<EnginesResponse> {
      const { data } = await requestRaw('GET', '/engines');
      return parseEnginesResponse(data);
    },

    async saveEngineAuth(req: EngineAuthRequest): Promise<EngineAuthResponse> {
      const { data } = await requestRaw('POST', '/engines/auth', req);
      return parseEngineAuthResponse(data);
    },

    async saveEngineModel(req: EngineModelRequest): Promise<EngineModelResponse> {
      const { data } = await requestRaw('POST', '/engines/model', req);
      return parseEngineModelResponse(data);
    },

    async startCLILogin(req: CLILoginStartRequest): Promise<CLILoginSession> {
      const { data } = await requestRaw('POST', '/engines/login/start', req);
      return parseCLILoginSession(data);
    },

    async getCLILogin(id: string): Promise<CLILoginSession> {
      const { data } = await requestRaw('GET', `/engines/login/${encodeURIComponent(id)}`);
      return parseCLILoginSession(data);
    },

    async submitCLILoginCode(id: string, code: string): Promise<CLILoginSession> {
      const { data } = await requestRaw('POST', `/engines/login/${encodeURIComponent(id)}/code`, { code });
      return parseCLILoginSession(data);
    },

    async cancelCLILogin(id: string): Promise<CLILoginSession> {
      const { data } = await requestRaw('DELETE', `/engines/login/${encodeURIComponent(id)}`);
      return parseCLILoginSession(data);
    },

    async listAddons(): Promise<AddonsResponse> {
      const { data } = await requestRaw('GET', '/addons');
      return parseAddonsResponse(data);
    },

    async prepullAddons(addons: string[]): Promise<void> {
      await requestRaw('POST', '/addons/prepull', { addons });
    },

    async configureAddon(name: string, req: ConfigureAddonRequest): Promise<ConfigureAddonResponse> {
      const { data } = await requestRaw('POST', `/addons/${encodeURIComponent(name)}`, req);
      return parseConfigureAddonResponse(data);
    },

    async startGoogleAuth(email: string): Promise<GoogleAuthStartResponse> {
      const { data } = await requestRaw('POST', '/addons/google/auth-start', { email });
      return parseGoogleAuthStartResponse(data);
    },

    async runTestTurn(channelId: string): Promise<TestTurnResponse> {
      const { data } = await requestRaw('POST', '/test-turn', { channel_id: channelId });
      return parseTestTurnResponse(data);
    },

    async provisionClusterHeartbeat(systemChannelId: string, timezone?: string): Promise<ClusterHeartbeatResponse> {
      const payload: { system_channel_id: string; timezone?: string } = { system_channel_id: systemChannelId };
      if (timezone !== undefined) payload.timezone = timezone;
      const { data } = await requestRaw('POST', '/heartbeat/cluster', payload);
      return parseClusterHeartbeatResponse(data);
    },

    async provisionMorningBrief(channelId: string, timezone?: string, assistantName?: string): Promise<MorningBriefResponse> {
      const payload: { channel_id: string; timezone?: string; assistant_name?: string } = { channel_id: channelId };
      if (timezone !== undefined) payload.timezone = timezone;
      if (assistantName !== undefined) payload.assistant_name = assistantName;
      const { data } = await requestRaw('POST', '/routines/morning-brief', payload);
      return parseMorningBriefResponse(data);
    },

    async provisionWeekAhead(channelId: string, timezone?: string): Promise<WeekAheadResponse> {
      const payload: { channel_id: string; timezone?: string } = { channel_id: channelId };
      if (timezone !== undefined) payload.timezone = timezone;
      const { data } = await requestRaw('POST', '/routines/week-ahead', payload);
      return parseWeekAheadResponse(data);
    },

    async provisionProactiveRoutines(channelId: string, timezone?: string): Promise<ProactiveRoutinesResponse> {
      const payload: { channel_id: string; timezone?: string } = { channel_id: channelId };
      if (timezone !== undefined) payload.timezone = timezone;
      const { data } = await requestRaw('POST', '/routines/proactive', payload);
      return parseProactiveRoutinesResponse(data);
    },

    async getWebhookStatus(signal?: AbortSignal): Promise<WebhookSyncStatusResponse> {
      const { data } = await requestRaw('GET', '/webhooks/status', undefined, signal);
      return parseWebhookSyncStatusResponse(data);
    },

    async syncWebhooks(opts?: { signal?: AbortSignal }): Promise<WebhookSyncStatusResponse> {
      const { data } = await requestRaw('POST', '/webhooks/sync', {}, opts?.signal);
      return parseWebhookSyncStatusResponse(data);
    },
  };
}
