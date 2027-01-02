import { vi } from 'vitest';
import { createApiClient, type SetupApiClient } from '../api/client';
import { deriveCompletedSteps, useWizardStore } from '../store/wizardStore';

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

export function requestUrl(input: RequestInfo | URL): string {
  return typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
}

export function setMockFetch(impl: typeof fetch) {
  const fetchMock = vi.fn<typeof fetch>(impl);
  useWizardStore.getState().setApiClient(createApiClient({ fetchImpl: fetchMock }));
  return fetchMock;
}

export function setDocHidden(hidden: boolean): void {
  Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
}

export function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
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
    configureAddon: vi.fn().mockResolvedValue({
      addon: 'google',
      mcp_servers: ['google'],
      callback_urls: ['https://oauth.example.com/google/callback'],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/42' },
    }),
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

export function resetWizardStore(overrides: Partial<ReturnType<typeof useWizardStore.getState>> = {}): void {
  window.localStorage.clear();
  useWizardStore.setState({
    view: { kind: 'ready' },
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
    banner: null,
    ...overrides,
  });
}
