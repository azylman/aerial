import type { Decorator } from '@storybook/react-vite';
import { createElement, Fragment, useLayoutEffect, useState, type ReactNode } from 'react';
import type { SetupApiClient } from '../api/client';
import type {
  AddonsResponse,
  DiscordBotIdentity,
  DiscordChannelInfo,
  EnginesResponse,
  GitHubInstallationsResponse,
  StatusResponse,
  WebhookSyncStatusResponse,
} from '../api/schemas';
import {
  deriveCompletedSteps,
  useWizardStore,
  type ActiveView,
  type BannerState,
  type ThemeMode,
  type WizardStepId,
  type WizardView,
} from '../store/wizardStore';

export const MOCK_DISCORD_BOT: DiscordBotIdentity = {
  id: '123456789012345678',
  username: 'aerial-assistant',
  global_name: 'Aerial',
  suggested_name: 'Aerial',
  invite_url: 'https://discord.com/oauth2/authorize?client_id=123456789012345678&scope=bot',
  message_content_intent: true,
};

export const MOCK_DISCORD_CHANNEL: DiscordChannelInfo = {
  id: '234567890123456789',
  name: 'general',
  guild_id: '345678901234567890',
  guild_name: 'Home Lab',
};

export const MOCK_DISCORD_CHANNELS: readonly DiscordChannelInfo[] = [
  MOCK_DISCORD_CHANNEL,
  {
    id: '234567890123456790',
    name: 'alerts',
    guild_id: '345678901234567890',
    guild_name: 'Home Lab',
  },
  {
    id: '234567890123456791',
    name: 'automation',
    guild_id: '345678901234567890',
    guild_name: 'Home Lab',
  },
];

export const MOCK_CLUSTER_READY: NonNullable<StatusResponse['cluster']> = {
  all_ready: true,
  components: [
    {
      name: 'eri',
      namespace: 'aerial',
      present: true,
      ready: true,
      ready_replicas: 1,
      desired_replicas: 1,
    },
    {
      name: 'synapse',
      namespace: 'aerial',
      present: true,
      ready: true,
      ready_replicas: 1,
      desired_replicas: 1,
    },
    {
      name: 'haro',
      namespace: 'aerial',
      present: true,
      ready: true,
      ready_replicas: 1,
      desired_replicas: 1,
    },
    {
      name: 'coven',
      namespace: 'aerial',
      present: true,
      ready: true,
      ready_replicas: 1,
      desired_replicas: 1,
    },
  ],
};

export const MOCK_STATUS_FIRST_BOOT: StatusResponse = {
  mode: 'first_boot',
  cluster_id: 'storybook-first-boot',
  infisical_ready: true,
  mode_info: {
    mode: 'first_boot',
    has_git_repository: false,
    infisical_project_slug: 'aerial-homelab',
  },
  cluster: MOCK_CLUSTER_READY,
  configured_keys: {
    DISCORD_BOT_TOKEN: false,
    GITHUB_APP_PRIVATE_KEY: false,
  },
  gateway_port: '8080',
};

export const MOCK_STATUS_DAY2: StatusResponse = {
  mode: 'day2',
  cluster_id: 'storybook-day2',
  infisical_ready: true,
  mode_info: {
    mode: 'day2',
    has_git_repository: true,
    config_repo_url: 'https://github.com/example/aerial-config.git',
    infisical_project_slug: 'aerial-homelab',
  },
  cluster: MOCK_CLUSTER_READY,
  configured_keys: {
    DISCORD_BOT_TOKEN: true,
    GITHUB_APP_PRIVATE_KEY: true,
    CLAUDE_CODE_OAUTH_TOKEN: true,
    ANTIGRAVITY_OAUTH_TOKEN: true,
    TAILSCALE_AUTHKEY: true,
    GOOGLE_OAUTH_CLIENT_SECRET: true,
    HA_TOKEN: true,
    CLOUDFLARE_MCP_TOKEN: true,
  },
  discord_bot: MOCK_DISCORD_BOT,
  discord_channel: MOCK_DISCORD_CHANNEL,
  funnel_fqdn: 'aerial-home.example.ts.net',
  gateway_port: '8080',
  google_oauth_connected: true,
  oauth_status: {
    providers: {
      google: { connected: true },
    },
  },
};

export const MOCK_ENGINES: EnginesResponse = {
  engines: [
    {
      id: 'agy',
      display_name: 'Antigravity',
      auth_modes: ['oauth', 'api_key'],
      default_model: 'gemini-4-neon-medium',
      models: [
        { id: 'gemini-4-neon-medium', display_name: 'Gemini 4 Neon (Medium)' },
        { id: 'gemini-4-neon-high', display_name: 'Gemini 4 Neon (High)' },
      ],
      secret_keys: ['GEMINI_HARNESS_API_KEY', 'ANTIGRAVITY_OAUTH_TOKEN'],
      supports_cli_login: true,
    },
    {
      id: 'claude',
      display_name: 'Claude Code',
      auth_modes: ['oauth', 'token'],
      default_model: 'claude-sonnet-4',
      models: [
        { id: 'claude-sonnet-4', display_name: 'Claude Sonnet 4' },
        { id: 'claude-opus-4', display_name: 'Claude Opus 4' },
      ],
      secret_keys: ['CLAUDE_CODE_OAUTH_TOKEN'],
      supports_cli_login: true,
    },
    {
      id: 'codex',
      display_name: 'Codex',
      auth_modes: ['device_code', 'api_key'],
      default_model: 'codex-mini',
      models: [{ id: 'codex-mini', display_name: 'Codex Mini' }],
      secret_keys: ['CODEX_AUTH_JSON'],
      supports_cli_login: true,
    },
  ],
};

export const MOCK_ADDONS: AddonsResponse = {
  addons: [
    { name: 'google', display_name: 'Google Workspace', multi_account: false },
    { name: 'homeassistant', display_name: 'Home Assistant', multi_account: false },
    { name: 'cloudflare', display_name: 'Cloudflare', multi_account: false },
    { name: 'bluesky', display_name: 'Bluesky', multi_account: true },
    { name: 'x', display_name: 'X (Twitter)', multi_account: true },
    { name: 'twilio', display_name: 'Twilio', multi_account: false },
  ],
};

export const MOCK_GITHUB_INSTALLATIONS: GitHubInstallationsResponse = {
  configured: true,
  app_id: 901234,
  install_url: 'https://github.com/apps/aerial-config-sync/installations/new',
  installation_id: 424242,
  installations: [{ id: 424242, account: 'example', account_type: 'User' }],
  repos: [
    {
      owner: 'example',
      name: 'aerial-config',
      full_name: 'example/aerial-config',
      clone_url: 'https://github.com/example/aerial-config.git',
      private: true,
    },
  ],
  template_create_url: 'https://github.com/new?template_name=aerial-config-example',
};

export const MOCK_WEBHOOK_SYNC_WIRED: WebhookSyncStatusResponse = {
  status: 'wired',
  funnel_ready: true,
  funnel_fqdn: 'aerial-home.example.ts.net',
  webhook_url: 'https://aerial-home.example.ts.net/webhooks/github',
  current_url: 'https://aerial-home.example.ts.net/webhooks/github',
  github_wired: true,
  github_events_configured: true,
  github_app_settings_url: 'https://github.com/settings/apps/aerial-config-sync',
  synapse_sync_pending: false,
};

export interface MockSetupClientOptions {
  status?: StatusResponse;
  engines?: EnginesResponse;
  addons?: AddonsResponse;
  githubInstallations?: GitHubInstallationsResponse;
  webhookStatus?: WebhookSyncStatusResponse;
  discordBot?: DiscordBotIdentity;
  discordChannels?: readonly DiscordChannelInfo[];
  overrides?: Partial<SetupApiClient>;
}

export function createMockSetupClient(options: MockSetupClientOptions = {}): SetupApiClient {
  const status = options.status ?? MOCK_STATUS_DAY2;
  const engines = options.engines ?? MOCK_ENGINES;
  const addons = options.addons ?? MOCK_ADDONS;
  const githubInstallations = options.githubInstallations ?? MOCK_GITHUB_INSTALLATIONS;
  const webhookStatus = options.webhookStatus ?? MOCK_WEBHOOK_SYNC_WIRED;
  const discordBot = options.discordBot ?? MOCK_DISCORD_BOT;
  const discordChannels = options.discordChannels ?? MOCK_DISCORD_CHANNELS;

  const baseClient: SetupApiClient = {
    async getStatus() {
      return structuredClone(status);
    },
    async verifyDiscord() {
      return structuredClone(discordBot);
    },
    async resolveDiscordChannel(channelId) {
      const found = discordChannels.find((ch) => ch.id === channelId) ?? MOCK_DISCORD_CHANNEL;
      return structuredClone(found);
    },
    async saveDiscordChannel(channelId) {
      const found = discordChannels.find((ch) => ch.id === channelId) ?? MOCK_DISCORD_CHANNEL;
      return structuredClone(found);
    },
    async listDiscordChannels() {
      return { channels: discordChannels.map((ch) => structuredClone(ch)) };
    },
    async createGitHubManifest() {
      return {
        manifest: { name: 'aerial-config-sync' },
        state: 'storybook-state',
      };
    },
    async getGitHubInstallations() {
      return structuredClone(githubInstallations);
    },
    async bootstrap() {
      return {
        bootstrapped: true,
        overrides_patched: true,
        direct_commit: true,
        identity_rule_rendered: true,
        cluster_heartbeat_status: 'active',
      };
    },
    async saveIdentity(req) {
      return {
        path: 'rules/10_user_common_01-identity.md',
        content: `# Identity\n\nAssistant name: ${req.assistant_name}\n`,
        pr_skipped: true,
      };
    },
    async listEngines() {
      return structuredClone(engines);
    },
    async saveEngineAuth(req) {
      return {
        engine: req.engine,
        ...(req.model !== undefined ? { model: req.model } : {}),
        stored_keys: Object.keys(req.secrets),
        patch_needed: false,
        storage: 'infisical',
        pr_skipped: true,
      };
    },
    async saveEngineModel(req) {
      return {
        engine: req.engine,
        model: req.model,
        pr_skipped: true,
      };
    },
    async startCLILogin(req) {
      return {
        id: 'storybook-login-session',
        engine: req.engine,
        status: 'awaiting_code',
        needs_code: true,
        saved: false,
        auth_url: 'https://example.com/oauth/device',
        user_code: 'ABCD-1234',
      };
    },
    async getCLILogin(id) {
      return {
        id,
        engine: 'agy',
        status: 'awaiting_code',
        needs_code: true,
        saved: false,
        auth_url: 'https://example.com/oauth/device',
        user_code: 'ABCD-1234',
      };
    },
    async submitCLILoginCode(id) {
      return {
        id,
        engine: 'agy',
        status: 'complete',
        needs_code: false,
        saved: true,
        storage: 'infisical',
      };
    },
    async cancelCLILogin(id) {
      return {
        id,
        engine: 'agy',
        status: 'cancelled',
        needs_code: false,
        saved: false,
      };
    },
    async listAddons() {
      return structuredClone(addons);
    },
    async prepullAddons() {
      return undefined;
    },
    async configureAddon(name) {
      return {
        addon: name,
        mcp_servers: [name],
        callback_urls: [],
        require_approval_tools: [],
        pr_skipped: true,
      };
    },
    async startGoogleAuth() {
      return {
        auth_url: 'https://accounts.example.com/o/oauth2/v2/auth',
        message: 'Open the consent URL to finish connecting Google Workspace.',
      };
    },
    async runTestTurn(channelId) {
      return {
        enqueued: true,
        status: 'sent',
        channel_id: channelId,
        message_id: 'storybook-msg-001',
      };
    },
    async provisionClusterHeartbeat() {
      return { cluster_heartbeat_status: 'active' };
    },
    async provisionMorningBrief() {
      return { status: 'active' };
    },
    async provisionWeekAhead() {
      return { status: 'active' };
    },
    async provisionProactiveRoutines() {
      return { status: 'active' };
    },
    async getWebhookStatus() {
      return structuredClone(webhookStatus);
    },
    async syncWebhooks() {
      return structuredClone(webhookStatus);
    },
  };

  return {
    ...baseClient,
    ...options.overrides,
  };
}

export interface WizardStoreSeed {
  view?: WizardView;
  activeView?: ActiveView;
  status?: StatusResponse | null;
  currentStep?: WizardStepId;
  assistantName?: string;
  avatarUrl?: string | null;
  timezone?: string;
  discordChannelId?: string;
  discordChannelName?: string;
  selectedAddons?: string[];
  addonQueueIndex?: number;
  savedAddons?: Record<string, boolean>;
  funnelPrSkipped?: boolean;
  banner?: BannerState | null;
  theme?: ThemeMode;
  apiClient?: SetupApiClient;
  clientOptions?: MockSetupClientOptions;
}

function seedWizardStore(seed: WizardStoreSeed): void {
  const status = seed.status === undefined ? MOCK_STATUS_DAY2 : seed.status;
  const client =
    seed.apiClient ??
    createMockSetupClient({
      ...(status !== null ? { status } : {}),
      ...seed.clientOptions,
    });

  useWizardStore.setState({
    apiClient: client,
    view: seed.view ?? { kind: 'ready' },
    activeView: seed.activeView ?? 'step',
    status,
    currentStep: seed.currentStep ?? 1,
    navigationDirection: 'forward',
    completedSteps: deriveCompletedSteps(status),
    assistantName: seed.assistantName ?? 'Aerial',
    avatarUrl: seed.avatarUrl ?? null,
    timezone: seed.timezone ?? 'America/Los_Angeles',
    discordChannelId: seed.discordChannelId ?? MOCK_DISCORD_CHANNEL.id,
    discordChannelName: seed.discordChannelName ?? MOCK_DISCORD_CHANNEL.name,
    selectedAddons: seed.selectedAddons ? [...seed.selectedAddons] : [],
    addonQueueIndex: seed.addonQueueIndex ?? 0,
    savedAddons: seed.savedAddons ? { ...seed.savedAddons } : {},
    addonDrafts: {},
    funnelPrSkipped: seed.funnelPrSkipped ?? false,
    banner: seed.banner ?? null,
    ...(seed.theme !== undefined ? { theme: seed.theme } : {}),
    // Prevent App mount hydration and step navigation from mutating the host Storybook URL.
    hydrate: async () => undefined,
    setStep: (step) => {
      useWizardStore.setState((prev) => ({
        activeView: 'step',
        currentStep: step,
        navigationDirection: prev.activeView === 'step' && step < prev.currentStep ? 'backward' : 'forward',
        banner: null,
      }));
    },
    openHub: () => {
      useWizardStore.setState({
        activeView: 'hub',
        navigationDirection: 'backward',
        banner: null,
      });
    },
    openStepFromHub: (step) => {
      useWizardStore.setState({
        activeView: 'step',
        currentStep: step,
        navigationDirection: 'forward',
        banner: null,
      });
    },
  });
}

interface WizardSeedBoundaryProps {
  seedKey: string;
  seed: WizardStoreSeed;
  children: ReactNode;
}

function WizardSeedBoundary({ seedKey, seed, children }: WizardSeedBoundaryProps) {
  const [seededKey, setSeededKey] = useState<string | null>(null);

  useLayoutEffect(() => {
    seedWizardStore(seed);
    setSeededKey(seedKey);
  }, [seedKey, seed]);

  if (seededKey !== seedKey) {
    return null;
  }
  return createElement(Fragment, null, children);
}

export function withWizardStore(seed: WizardStoreSeed): Decorator {
  return (Story, context) => {
    const theme =
      context.globals['theme'] === 'light' || context.globals['theme'] === 'dark'
        ? context.globals['theme']
        : undefined;
    const mergedSeed: WizardStoreSeed =
      theme !== undefined && seed.theme === undefined ? { ...seed, theme } : seed;

    return createElement(
      WizardSeedBoundary,
      { seedKey: context.id, seed: mergedSeed, children: createElement(Story) },
    );
  };
}
