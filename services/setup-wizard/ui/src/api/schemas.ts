export type WizardMode = 'first_boot' | 'day2';

export interface ModeInfo {
  mode: WizardMode;
  has_git_repository?: boolean;
  config_repo_url?: string;
  infisical_project_slug?: string;
}

export interface ComponentStatus {
  name: string;
  namespace: string;
  present: boolean;
  ready: boolean;
  ready_replicas: number;
  desired_replicas: number;
}

export interface ClusterSummary {
  all_ready: boolean;
  components: ComponentStatus[];
}

export interface DiscordBotIdentity {
  id: string;
  username: string;
  global_name?: string;
  suggested_name?: string;
  avatar_url?: string;
  invite_url?: string;
  message_content_intent?: boolean;
}

export interface DiscordChannelInfo {
  id: string;
  name: string;
  guild_id?: string;
  guild_name?: string;
}

export interface DiscordChannelsResponse {
  channels: DiscordChannelInfo[];
}

export interface StatusResponse {
  mode: WizardMode;
  cluster_id?: string;
  infisical_ready?: boolean;
  mode_info?: ModeInfo;
  cluster?: ClusterSummary;
  configured_keys?: Record<string, boolean>;
  discord_bot?: DiscordBotIdentity;
  discord_channel?: DiscordChannelInfo;
  funnel_fqdn?: string;
  gateway_port?: string;
  google_oauth_connected?: boolean;
  oauth_status?: unknown;
  oauth_status_error?: string;
}

export interface PRResult {
  number?: number;
  url?: string;
  html_url?: string;
  branch?: string;
  direct_commit?: boolean;
}

export interface ConfigPRParams {
  github_app_id?: number;
  github_installation_id?: number;
  github_private_key_pem?: string;
  config_repo_owner?: string;
  config_repo_name?: string;
  base_branch?: string;
}

export interface GitHubManifestRequest {
  name: string;
  url: string;
  redirect_url: string;
  setup_url: string;
  public: boolean;
}

export interface GitHubManifestResponse {
  manifest: Record<string, unknown>;
  state: string;
}

export interface GitHubInstallation {
  id: number;
  account?: string;
  account_type?: string;
}

export interface GitHubRepoSummary {
  owner: string;
  name: string;
  full_name: string;
  clone_url?: string;
  private?: boolean;
}

export interface GitHubInstallationsResponse {
  configured: boolean;
  app_id?: number;
  install_url?: string;
  installation_id?: number;
  installations: GitHubInstallation[];
  repos: GitHubRepoSummary[];
  template_create_url: string;
}

export interface BootstrapRequest extends ConfigPRParams {
  discord_bot_token?: string;
  assistant_name?: string;
  system_channel_id?: string;
  timezone?: string;
  admin_user?: string;
  provision_cluster_heartbeat?: boolean;
  config_repo_url: string;
}

export interface BootstrapResponse {
  bootstrapped: boolean;
  overrides_patched?: boolean;
  overrides_warning?: string;
  direct_commit?: boolean;
  overrides_pr_included?: boolean;
  pr_skipped?: boolean;
  identity_rule_rendered?: boolean;
  identity_pr?: PRResult;
  cluster_heartbeat_status?: string;
}

export interface IdentityRequest extends ConfigPRParams {
  assistant_name: string;
}

export interface IdentityResponse {
  path: string;
  content: string;
  pr?: PRResult;
  pr_skipped?: boolean;
}

export interface EngineModel {
  id: string;
  display_name: string;
}

export interface EngineInfo {
  id: string;
  display_name: string;
  auth_modes: string[];
  default_model?: string;
  models: EngineModel[];
  secret_keys: string[];
  supports_cli_login: boolean;
}

export interface EnginesResponse {
  engines: EngineInfo[];
}

export interface EngineAuthRequest extends ConfigPRParams {
  engine: string;
  model?: string;
  environment?: string;
  set_default?: boolean;
  secrets: Record<string, string>;
  project_id?: string;
}

export interface EngineAuthResponse {
  engine: string;
  model?: string;
  stored_keys: string[];
  patch_needed: boolean;
  storage: string;
  pr?: PRResult;
  pr_skipped?: boolean;
}

export interface EngineModelRequest extends ConfigPRParams {
  engine: string;
  model: string;
}

export interface EngineModelResponse {
  engine: string;
  model: string;
  pr?: PRResult;
  pr_skipped?: boolean;
}

export interface CLILoginStartRequest extends ConfigPRParams {
  engine: string;
  model?: string;
  environment?: string;
  set_default?: boolean;
  project_id?: string;
}

export interface CLILoginSession {
  id: string;
  engine: string;
  status: string;
  needs_code: boolean;
  saved: boolean;
  updated_at?: string;
  auth_url?: string;
  user_code?: string;
  error?: string;
  secret_key?: string;
  storage?: string;
  pr?: PRResult;
  direct_commit?: boolean;
}

export interface AddonCatalogEntry {
  name: string;
  display_name: string;
  multi_account: boolean;
}

export interface AddonsResponse {
  addons: AddonCatalogEntry[];
}

export interface SocialAccountInput {
  alias: string;
  handle?: string;
  scopes?: string[];
  require_approval_on_writes?: boolean;
  watch_events?: boolean;
  channel_id?: string;
}

export interface ConfigureAddonRequest extends ConfigPRParams {
  project_id?: string;
  secrets?: Record<string, string>;
  hostname?: string;
  client_id?: string;
  callback_base_url?: string;
  accounts?: SocialAccountInput[];
  channel_id?: string;
  timezone?: string;
  primary_email?: string;
  assistant_email?: string;
  enable_gmail?: boolean;
  enable_calendar?: boolean;
  twilio_account_sid?: string;
  twilio_from_number?: string;
  public_webhook_base_url?: string;
  default_discord_channel?: string;
  sms_reply_allowlist?: string[];
}

export interface ConfigureAddonResponse {
  addon: string;
  mcp_servers: string[];
  callback_urls: string[];
  require_approval_tools: string[];
  pr?: PRResult;
  pr_skipped?: boolean;
  heartbeat_status?: string;
  watches_status?: string;
  twilio_webhooks_status?: string;
  twilio_webhooks_error?: string;
}

export interface GoogleAuthStartResponse {
  auth_url: string;
  message?: string;
}

export interface TestTurnResponse {
  enqueued: boolean;
  status: string;
  channel_id: string;
  message_id?: string;
}

export interface ClusterHeartbeatResponse {
  cluster_heartbeat_status: string;
}

export interface MorningBriefResponse {
  status: string;
}

export interface WeekAheadResponse {
  status: string;
}

export interface ProactiveRoutinesResponse {
  status: string;
}

export type WebhookSyncStatusKind =
  | 'waiting_for_funnel'
  | 'wired'
  | 'github_app_not_configured'
  | 'funnel_error';

export interface WebhookSyncStatusResponse {
  status: WebhookSyncStatusKind;
  funnel_ready: boolean;
  funnel_fqdn?: string;
  webhook_url?: string;
  current_url?: string;
  github_wired: boolean;
  github_events_configured: boolean;
  github_app_settings_url?: string;
  synapse_sync_pending?: boolean;
  funnel_error_code?: string;
  funnel_error?: string;
  funnel_enable_url?: string;
  funnel_stage?: string;
  funnel_stage_message?: string;
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function asString(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined;
}

function asBoolean(value: unknown): boolean | undefined {
  return typeof value === 'boolean' ? value : undefined;
}

function asNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function asStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is string => typeof item === 'string');
}

function parseBoolMap(value: unknown): Record<string, boolean> | undefined {
  if (!isRecord(value)) return undefined;
  const out: Record<string, boolean> = {};
  for (const [k, v] of Object.entries(value)) {
    if (typeof v === 'boolean') {
      out[k] = v;
    }
  }
  return out;
}

function parsePRResult(value: unknown): PRResult | undefined {
  if (!isRecord(value)) return undefined;
  const out: PRResult = {};
  const num = asNumber(value['number']);
  if (num !== undefined) out.number = num;
  const url = asString(value['url']);
  if (url !== undefined) out.url = url;
  const htmlUrl = asString(value['html_url']);
  if (htmlUrl !== undefined) out.html_url = htmlUrl;
  const branch = asString(value['branch']);
  if (branch !== undefined) out.branch = branch;
  const direct = asBoolean(value['direct_commit']);
  if (direct !== undefined) out.direct_commit = direct;
  return out;
}

export function parseDiscordBotIdentity(value: unknown): DiscordBotIdentity {
  if (!isRecord(value)) {
    throw new Error('Invalid Discord bot identity response');
  }
  const id = asString(value['id']);
  const username = asString(value['username']);
  if (id === undefined || username === undefined) {
    throw new Error('Discord bot identity missing id or username');
  }
  const out: DiscordBotIdentity = { id, username };
  const globalName = asString(value['global_name']);
  if (globalName !== undefined) out.global_name = globalName;
  const suggestedName = asString(value['suggested_name']);
  if (suggestedName !== undefined) out.suggested_name = suggestedName;
  const avatarUrl = asString(value['avatar_url']);
  if (avatarUrl !== undefined) out.avatar_url = avatarUrl;
  const inviteUrl = asString(value['invite_url']);
  if (inviteUrl !== undefined) out.invite_url = inviteUrl;
  const intent = asBoolean(value['message_content_intent']);
  if (intent !== undefined) out.message_content_intent = intent;
  return out;
}

export function parseDiscordChannelInfo(value: unknown): DiscordChannelInfo {
  if (!isRecord(value)) {
    throw new Error('Invalid Discord channel response');
  }
  const id = asString(value['id']);
  const name = asString(value['name']);
  if (id === undefined || name === undefined) {
    throw new Error('Discord channel response missing id or name');
  }
  const out: DiscordChannelInfo = { id, name };
  const guildId = asString(value['guild_id']);
  if (guildId !== undefined) out.guild_id = guildId;
  const guildName = asString(value['guild_name']);
  if (guildName !== undefined) out.guild_name = guildName;
  return out;
}

export function parseDiscordChannelsResponse(value: unknown): DiscordChannelsResponse {
  if (!isRecord(value) || !Array.isArray(value['channels'])) {
    throw new Error('Invalid Discord channels response');
  }
  return {
    channels: value['channels'].map((item) => parseDiscordChannelInfo(item)),
  };
}

function parseComponentStatus(value: unknown): ComponentStatus | undefined {
  if (!isRecord(value)) return undefined;
  const name = asString(value['name']);
  const namespace = asString(value['namespace']);
  const present = asBoolean(value['present']);
  const ready = asBoolean(value['ready']);
  const readyReplicas = asNumber(value['ready_replicas']);
  const desiredReplicas = asNumber(value['desired_replicas']);
  if (
    name === undefined ||
    namespace === undefined ||
    present === undefined ||
    ready === undefined ||
    readyReplicas === undefined ||
    desiredReplicas === undefined
  ) {
    return undefined;
  }
  return {
    name,
    namespace,
    present,
    ready,
    ready_replicas: readyReplicas,
    desired_replicas: desiredReplicas,
  };
}

export function parseStatusResponse(value: unknown): StatusResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid status response');
  }
  const rawMode = asString(value['mode']);
  const mode: WizardMode = rawMode === 'day2' ? 'day2' : 'first_boot';
  const out: StatusResponse = { mode };

  const clusterId = asString(value['cluster_id']);
  if (clusterId !== undefined) out.cluster_id = clusterId;
  const infisicalReady = asBoolean(value['infisical_ready']);
  if (infisicalReady !== undefined) out.infisical_ready = infisicalReady;

  if (isRecord(value['mode_info'])) {
    const mi = value['mode_info'];
    const info: ModeInfo = {
      mode: asString(mi['mode']) === 'day2' ? 'day2' : 'first_boot',
    };
    const hasGit = asBoolean(mi['has_git_repository']);
    if (hasGit !== undefined) info.has_git_repository = hasGit;
    const repoUrl = asString(mi['config_repo_url']);
    if (repoUrl !== undefined) info.config_repo_url = repoUrl;
    const slug = asString(mi['infisical_project_slug']);
    if (slug !== undefined) info.infisical_project_slug = slug;
    out.mode_info = info;
  }

  if (isRecord(value['cluster'])) {
    const cl = value['cluster'];
    const components: ComponentStatus[] = [];
    if (Array.isArray(cl['components'])) {
      for (const item of cl['components']) {
        const parsed = parseComponentStatus(item);
        if (parsed !== undefined) {
          components.push(parsed);
        }
      }
    }
    out.cluster = {
      all_ready: asBoolean(cl['all_ready']) ?? false,
      components,
    };
  }

  const keys = parseBoolMap(value['configured_keys']);
  if (keys !== undefined) out.configured_keys = keys;

  if (isRecord(value['discord_bot'])) {
    out.discord_bot = parseDiscordBotIdentity(value['discord_bot']);
  }

  if (isRecord(value['discord_channel'])) {
    out.discord_channel = parseDiscordChannelInfo(value['discord_channel']);
  }

  const funnelFqdn = asString(value['funnel_fqdn']);
  if (funnelFqdn !== undefined) out.funnel_fqdn = funnelFqdn;

  const gatewayPort = asString(value['gateway_port']);
  if (gatewayPort !== undefined) out.gateway_port = gatewayPort;

  const googleOAuthConnected = asBoolean(value['google_oauth_connected']);
  if (googleOAuthConnected !== undefined) out.google_oauth_connected = googleOAuthConnected;

  if ('oauth_status' in value) {
    out.oauth_status = value['oauth_status'];
  }
  const oauthErr = asString(value['oauth_status_error']);
  if (oauthErr !== undefined) out.oauth_status_error = oauthErr;

  return out;
}

export function parseGitHubInstallationsResponse(value: unknown): GitHubInstallationsResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid GitHub installations response');
  }
  const configured = asBoolean(value['configured']) ?? false;
  const templateUrl = asString(value['template_create_url']) ?? '';
  const installations: GitHubInstallation[] = [];
  if (Array.isArray(value['installations'])) {
    for (const item of value['installations']) {
      if (!isRecord(item)) continue;
      const id = asNumber(item['id']);
      if (id === undefined) continue;
      const inst: GitHubInstallation = { id };
      const account = asString(item['account']);
      if (account !== undefined) inst.account = account;
      const accountType = asString(item['account_type']);
      if (accountType !== undefined) inst.account_type = accountType;
      installations.push(inst);
    }
  }
  const repos: GitHubRepoSummary[] = [];
  if (Array.isArray(value['repos'])) {
    for (const item of value['repos']) {
      if (!isRecord(item)) continue;
      const owner = asString(item['owner']) ?? '';
      const name = asString(item['name']) ?? '';
      const fullName = asString(item['full_name']) ?? (owner && name ? `${owner}/${name}` : '');
      if (!fullName) continue;
      const repo: GitHubRepoSummary = { owner, name, full_name: fullName };
      const cloneUrl = asString(item['clone_url']);
      if (cloneUrl !== undefined) repo.clone_url = cloneUrl;
      const isPrivate = asBoolean(item['private']);
      if (isPrivate !== undefined) repo.private = isPrivate;
      repos.push(repo);
    }
  }
  const out: GitHubInstallationsResponse = {
    configured,
    installations,
    repos,
    template_create_url: templateUrl,
  };
  const appId = asNumber(value['app_id']);
  if (appId !== undefined) out.app_id = appId;
  const installUrl = asString(value['install_url']);
  if (installUrl !== undefined) out.install_url = installUrl;
  const installId = asNumber(value['installation_id']);
  if (installId !== undefined) out.installation_id = installId;
  return out;
}

export function parseBootstrapResponse(value: unknown): BootstrapResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid bootstrap response');
  }
  const out: BootstrapResponse = {
    bootstrapped: asBoolean(value['bootstrapped']) ?? false,
  };
  const overridesPatched = asBoolean(value['overrides_patched']);
  if (overridesPatched !== undefined) out.overrides_patched = overridesPatched;
  const overridesWarning = asString(value['overrides_warning']);
  if (overridesWarning !== undefined) out.overrides_warning = overridesWarning;
  const directCommit = asBoolean(value['direct_commit']);
  if (directCommit !== undefined) out.direct_commit = directCommit;
  const overridesPR = asBoolean(value['overrides_pr_included']);
  if (overridesPR !== undefined) out.overrides_pr_included = overridesPR;
  const prSkipped = asBoolean(value['pr_skipped']);
  if (prSkipped !== undefined) out.pr_skipped = prSkipped;
  const identityRendered = asBoolean(value['identity_rule_rendered']);
  if (identityRendered !== undefined) out.identity_rule_rendered = identityRendered;
  const identityPR = parsePRResult(value['identity_pr']);
  if (identityPR !== undefined) out.identity_pr = identityPR;
  const hbStatus = asString(value['cluster_heartbeat_status']);
  if (hbStatus !== undefined) out.cluster_heartbeat_status = hbStatus;
  return out;
}

export function parseIdentityResponse(value: unknown): IdentityResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid identity response');
  }
  const path = asString(value['path']);
  const content = asString(value['content']);
  if (path === undefined || content === undefined) {
    throw new Error('Identity response missing path or content');
  }
  const out: IdentityResponse = { path, content };
  const pr = parsePRResult(value['pr']);
  if (pr !== undefined) out.pr = pr;
  const prSkipped = asBoolean(value['pr_skipped']);
  if (prSkipped !== undefined) out.pr_skipped = prSkipped;
  return out;
}

function parseEngineModels(value: unknown): EngineModel[] {
  if (!Array.isArray(value)) return [];
  const models: EngineModel[] = [];
  for (const item of value) {
    if (typeof item === 'string') {
      if (item) {
        models.push({ id: item, display_name: item });
      }
      continue;
    }
    if (!isRecord(item)) continue;
    const id = asString(item['id']);
    if (!id) continue;
    const displayName = asString(item['display_name']) ?? id;
    models.push({ id, display_name: displayName });
  }
  return models;
}

export function parseEnginesResponse(value: unknown): EnginesResponse {
  if (!isRecord(value) || !Array.isArray(value['engines'])) {
    throw new Error('Invalid engines response');
  }
  const engines: EngineInfo[] = [];
  for (const item of value['engines']) {
    if (!isRecord(item)) continue;
    const id = asString(item['id']);
    if (!id) continue;
    const authModes = asStringArray(item['auth_modes']);
    const supportsCli =
      authModes.includes('oauth') ||
      authModes.includes('device_code') ||
      Boolean(asBoolean(item['supports_cli_login']));
    const info: EngineInfo = {
      id,
      display_name: asString(item['display_name']) ?? id,
      auth_modes: authModes,
      models: parseEngineModels(item['models']),
      secret_keys: asStringArray(item['secret_keys']),
      supports_cli_login: supportsCli,
    };
    const defaultModel = asString(item['default_model']);
    if (defaultModel !== undefined) info.default_model = defaultModel;
    engines.push(info);
  }
  return { engines };
}

export function parseEngineAuthResponse(value: unknown): EngineAuthResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid engine auth response');
  }
  const engine = asString(value['engine']);
  const storage = asString(value['storage']);
  if (engine === undefined || storage === undefined) {
    throw new Error('Engine auth response missing engine or storage');
  }
  const out: EngineAuthResponse = {
    engine,
    stored_keys: asStringArray(value['stored_keys']),
    patch_needed: asBoolean(value['patch_needed']) ?? false,
    storage,
  };
  const model = asString(value['model']);
  if (model !== undefined) out.model = model;
  const pr = parsePRResult(value['pr']);
  if (pr !== undefined) out.pr = pr;
  const prSkipped = asBoolean(value['pr_skipped']);
  if (prSkipped !== undefined) out.pr_skipped = prSkipped;
  return out;
}

export function parseEngineModelResponse(value: unknown): EngineModelResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid engine model response');
  }
  const engine = asString(value['engine']);
  const model = asString(value['model']);
  if (engine === undefined || model === undefined) {
    throw new Error('Engine model response missing engine or model');
  }
  const out: EngineModelResponse = { engine, model };
  const pr = parsePRResult(value['pr']);
  if (pr !== undefined) out.pr = pr;
  const prSkipped = asBoolean(value['pr_skipped']);
  if (prSkipped !== undefined) out.pr_skipped = prSkipped;
  return out;
}

export function parseCLILoginSession(value: unknown): CLILoginSession {
  if (!isRecord(value)) {
    throw new Error('Invalid CLI login session response');
  }
  const id = asString(value['id']);
  const engine = asString(value['engine']);
  const status = asString(value['status']);
  if (id === undefined || engine === undefined || status === undefined) {
    throw new Error('CLI login session missing required fields');
  }
  const out: CLILoginSession = {
    id,
    engine,
    status,
    needs_code: asBoolean(value['needs_code']) ?? false,
    saved: asBoolean(value['saved']) ?? false,
  };
  const updatedAt = asString(value['updated_at']);
  if (updatedAt !== undefined) out.updated_at = updatedAt;
  const authUrl = asString(value['auth_url']);
  if (authUrl !== undefined) out.auth_url = authUrl;
  const userCode = asString(value['user_code']);
  if (userCode !== undefined) out.user_code = userCode;
  const err = asString(value['error']);
  if (err !== undefined) out.error = err;
  const secretKey = asString(value['secret_key']);
  if (secretKey !== undefined) out.secret_key = secretKey;
  const storage = asString(value['storage']);
  if (storage !== undefined) out.storage = storage;
  const pr = parsePRResult(value['pr']);
  if (pr !== undefined) out.pr = pr;
  const direct = asBoolean(value['direct_commit']);
  if (direct !== undefined) out.direct_commit = direct;
  return out;
}

export function parseAddonsResponse(value: unknown): AddonsResponse {
  if (!isRecord(value) || !Array.isArray(value['addons'])) {
    throw new Error('Invalid addons response');
  }
  const addons: AddonCatalogEntry[] = [];
  for (const item of value['addons']) {
    if (!isRecord(item)) continue;
    const name = asString(item['name']);
    const displayName = asString(item['display_name']);
    if (!name || !displayName) continue;
    addons.push({
      name,
      display_name: displayName,
      multi_account: asBoolean(item['multi_account']) ?? false,
    });
  }
  return { addons };
}

export function parseConfigureAddonResponse(value: unknown): ConfigureAddonResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid configure addon response');
  }
  const addon = asString(value['addon']);
  if (addon === undefined) {
    throw new Error('Configure addon response missing addon');
  }
  const out: ConfigureAddonResponse = {
    addon,
    mcp_servers: asStringArray(value['mcp_servers']),
    callback_urls: asStringArray(value['callback_urls']),
    require_approval_tools: asStringArray(value['require_approval_tools']),
  };
  const pr = parsePRResult(value['pr']);
  if (pr !== undefined) out.pr = pr;
  const prSkipped = asBoolean(value['pr_skipped']);
  if (prSkipped !== undefined) out.pr_skipped = prSkipped;
  const hb = asString(value['heartbeat_status']);
  if (hb !== undefined) out.heartbeat_status = hb;
  const watches = asString(value['watches_status']);
  if (watches !== undefined) out.watches_status = watches;
  const twilioWebhooksStatus = asString(value['twilio_webhooks_status']);
  if (twilioWebhooksStatus !== undefined) out.twilio_webhooks_status = twilioWebhooksStatus;
  const twilioWebhooksError = asString(value['twilio_webhooks_error']);
  if (twilioWebhooksError !== undefined) out.twilio_webhooks_error = twilioWebhooksError;
  return out;
}

export function parseGoogleAuthStartResponse(value: unknown): GoogleAuthStartResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid Google auth start response');
  }
  const authUrl = asString(value['auth_url']);
  if (!authUrl) {
    throw new Error('Google auth start response missing auth_url');
  }
  const out: GoogleAuthStartResponse = { auth_url: authUrl };
  const message = asString(value['message']);
  if (message !== undefined) out.message = message;
  return out;
}

export function parseTestTurnResponse(value: unknown): TestTurnResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid test turn response');
  }
  const status = asString(value['status']);
  const channelId = asString(value['channel_id']);
  if (status === undefined || channelId === undefined) {
    throw new Error('Test turn response missing status or channel_id');
  }
  const out: TestTurnResponse = {
    enqueued: asBoolean(value['enqueued']) ?? false,
    status,
    channel_id: channelId,
  };
  const msgId = asString(value['message_id']);
  if (msgId !== undefined) out.message_id = msgId;
  return out;
}

export function parseClusterHeartbeatResponse(value: unknown): ClusterHeartbeatResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid cluster heartbeat response');
  }
  const status = asString(value['cluster_heartbeat_status']);
  if (status === undefined) {
    throw new Error('Cluster heartbeat response missing status');
  }
  return { cluster_heartbeat_status: status };
}

export function parseMorningBriefResponse(value: unknown): MorningBriefResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid morning brief response');
  }
  const status = asString(value['status']);
  if (status === undefined) {
    throw new Error('Morning brief response missing status');
  }
  return { status };
}

export function parseWeekAheadResponse(value: unknown): WeekAheadResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid week ahead response');
  }
  const status = asString(value['status']);
  if (status === undefined) {
    throw new Error('Week ahead response missing status');
  }
  return { status };
}

export function parseProactiveRoutinesResponse(value: unknown): ProactiveRoutinesResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid proactive routines response');
  }
  const status = asString(value['status']);
  if (status === undefined) {
    throw new Error('Proactive routines response missing status');
  }
  return { status };
}

function isWebhookSyncStatusKind(value: string | undefined): value is WebhookSyncStatusKind {
  return (
    value === 'waiting_for_funnel' ||
    value === 'wired' ||
    value === 'github_app_not_configured' ||
    value === 'funnel_error'
  );
}

export function parseWebhookSyncStatusResponse(value: unknown): WebhookSyncStatusResponse {
  if (!isRecord(value)) {
    throw new Error('Invalid webhook sync status response');
  }
  const status = asString(value['status']);
  if (!isWebhookSyncStatusKind(status)) {
    throw new Error('Webhook sync status response missing or invalid status');
  }
  const out: WebhookSyncStatusResponse = {
    status,
    funnel_ready: asBoolean(value['funnel_ready']) ?? false,
    github_wired: asBoolean(value['github_wired']) ?? false,
    github_events_configured: asBoolean(value['github_events_configured']) ?? false,
  };
  const funnelFqdn = asString(value['funnel_fqdn']);
  if (funnelFqdn !== undefined) out.funnel_fqdn = funnelFqdn;
  const webhookUrl = asString(value['webhook_url']);
  if (webhookUrl !== undefined) out.webhook_url = webhookUrl;
  const currentUrl = asString(value['current_url']);
  if (currentUrl !== undefined) out.current_url = currentUrl;
  const settingsUrl = asString(value['github_app_settings_url']);
  if (settingsUrl !== undefined) out.github_app_settings_url = settingsUrl;
  const syncPending = asBoolean(value['synapse_sync_pending']);
  if (syncPending !== undefined) out.synapse_sync_pending = syncPending;
  const funnelErrorCode = asString(value['funnel_error_code']);
  if (funnelErrorCode !== undefined) out.funnel_error_code = funnelErrorCode;
  const funnelError = asString(value['funnel_error']);
  if (funnelError !== undefined) out.funnel_error = funnelError;
  const funnelEnableUrl = asString(value['funnel_enable_url']);
  if (funnelEnableUrl !== undefined) out.funnel_enable_url = funnelEnableUrl;
  const funnelStage = asString(value['funnel_stage']);
  if (funnelStage !== undefined) out.funnel_stage = funnelStage;
  const funnelStageMessage = asString(value['funnel_stage_message']);
  if (funnelStageMessage !== undefined) out.funnel_stage_message = funnelStageMessage;
  return out;
}
