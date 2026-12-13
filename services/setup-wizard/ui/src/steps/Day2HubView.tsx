import type { ReactNode } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { StatusResponse } from '../api/schemas';
import { useWizardStore, type WizardStepId } from '../store/wizardStore';

const DISCORD_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
  </svg>
);

const REPO_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="6" cy="6" r="3" />
    <circle cx="18" cy="6" r="3" />
    <circle cx="6" cy="18" r="3" />
    <path d="M6 9v6" />
    <path d="M18 9a9 9 0 0 1-9 9" />
  </svg>
);

const ENGINE_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <rect x="4" y="4" width="16" height="16" rx="3" />
    <rect x="9" y="9" width="6" height="6" rx="1" />
    <path d="M9 1v3M15 1v3M9 20v3M15 20v3M20 9h3M20 15h3M1 9h3M1 15h3" />
  </svg>
);

const REMOTE_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <circle cx="12" cy="12" r="10" />
    <path d="M2 12h20" />
    <path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z" />
  </svg>
);

const APPS_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <rect x="3" y="3" width="7" height="7" rx="1.5" />
    <rect x="14" y="3" width="7" height="7" rx="1.5" />
    <rect x="3" y="14" width="7" height="7" rx="1.5" />
    <rect x="14" y="14" width="7" height="7" rx="1.5" />
  </svg>
);

const CHEVRON_ICON = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M9 18l6-6-6-6" />
  </svg>
);

const ENGINE_PROVIDERS: ReadonlyArray<{ key: string; label: string }> = [
  { key: 'GEMINI_HARNESS_API_KEY', label: 'Gemini' },
  { key: 'ANTIGRAVITY_OAUTH_TOKEN', label: 'Antigravity' },
  { key: 'CLAUDE_CODE_OAUTH_TOKEN', label: 'Claude' },
  { key: 'CODEX_AUTH_JSON', label: 'Codex' },
  { key: 'MUSE_AUTH_JSON', label: 'Muse' },
];

function formatRepoLabel(url: string | undefined): string | null {
  if (!url) return null;
  const cleaned = url.trim().replace(/\.git$/i, '');
  const match = /github\.com[/:]([^/]+\/[^/]+)$/i.exec(cleaned);
  return match?.[1] ?? (cleaned || null);
}

export function deriveConfiguredProviders(keys: Record<string, boolean> | undefined): string[] {
  if (!keys) return [];
  const providers: string[] = [];
  for (const { key, label } of ENGINE_PROVIDERS) {
    if (keys[key]) {
      providers.push(label);
    }
  }
  return providers;
}

export function deriveConnectedApps(status: StatusResponse | null): string[] {
  const keys = status?.configured_keys ?? {};
  const apps: string[] = [];
  if (status?.google_oauth_connected || keys['GOOGLE_OAUTH_CLIENT_SECRET']) {
    apps.push('Google');
  }
  if (keys['HA_TOKEN']) {
    apps.push('Home Assistant');
  }
  if (
    keys['BLUESKY_APP_PASSWORD'] ||
    keys['BSKY_APP_PASSWORD'] ||
    Object.entries(keys).some(
      ([k, v]) => v && (k.startsWith('BLUESKY_') || k.startsWith('BSKY_')),
    )
  ) {
    apps.push('Bluesky');
  }
  if (keys['X_OAUTH_CLIENT_SECRET'] || keys['X_ACCESS_TOKEN']) {
    apps.push('X');
  }
  if (keys['TWILIO_AUTH_TOKEN'] || keys['TWILIO_ACCOUNT_SID']) {
    apps.push('Phone');
  }
  if (keys['CLOUDFLARE_MCP_TOKEN']) {
    apps.push('Cloudflare');
  }
  return apps;
}

interface HubCardItem {
  id: string;
  title: string;
  summary: string;
  configured: boolean;
  targetStep: WizardStepId;
  tone: 'accent' | 'info' | 'ok' | 'warn';
  icon: ReactNode;
}

export function Day2HubView() {
  const { status, assistantName, discordChannelName, openStepFromHub } = useWizardStore(
    useShallow((s) => ({
      status: s.status,
      assistantName: s.assistantName,
      discordChannelName: s.discordChannelName,
      openStepFromHub: s.openStepFromHub,
    })),
  );

  const keys = status?.configured_keys ?? {};

  const discordConfigured = Boolean(keys['DISCORD_BOT_TOKEN'] || status?.discord_bot);
  const botHandle = status?.discord_bot?.username ? `@${status.discord_bot.username}` : null;
  const channelLabel = discordChannelName ? `#${discordChannelName}` : null;
  const discordSummary = discordConfigured
    ? [assistantName, botHandle, channelLabel].filter(Boolean).join(' · ')
    : 'Connect your Discord bot and default channel';

  const repoConfigured = Boolean(
    status?.mode_info?.has_git_repository || keys['GITHUB_APP_PRIVATE_KEY'],
  );
  const repoSlug = formatRepoLabel(status?.mode_info?.config_repo_url);
  const repoSummary = repoSlug
    ? repoSlug
    : repoConfigured
      ? 'Configuration repository connected'
      : 'Connect your GitHub configuration repository';

  const providers = deriveConfiguredProviders(keys);
  const engineConfigured = providers.length > 0;
  const engineSummary = engineConfigured
    ? providers.join(', ')
    : 'Choose and authenticate an AI engine';

  const remoteConfigured = Boolean(keys['TAILSCALE_AUTHKEY'] || status?.funnel_fqdn);
  const remoteSummary = status?.funnel_fqdn
    ? status.funnel_fqdn
    : remoteConfigured
      ? 'Tailscale Funnel enabled'
      : 'Optional · Enable public webhooks via Tailscale';

  const connectedApps = deriveConnectedApps(status);
  const appsConfigured = connectedApps.length > 0;
  const appsSummary = appsConfigured
    ? connectedApps.join(', ')
    : 'Google, Home Assistant, Bluesky, X, Phone, Cloudflare';

  const cards: HubCardItem[] = [
    {
      id: 'discord',
      title: 'Assistant & Discord',
      summary: discordSummary,
      configured: discordConfigured,
      targetStep: 2,
      tone: 'accent',
      icon: DISCORD_ICON,
    },
    {
      id: 'github',
      title: 'GitHub Repository',
      summary: repoSummary,
      configured: repoConfigured,
      targetStep: 3,
      tone: 'info',
      icon: REPO_ICON,
    },
    {
      id: 'engine',
      title: 'AI Engine',
      summary: engineSummary,
      configured: engineConfigured,
      targetStep: 4,
      tone: 'ok',
      icon: ENGINE_ICON,
    },
    {
      id: 'remote',
      title: 'Remote Access',
      summary: remoteSummary,
      configured: remoteConfigured,
      targetStep: 5,
      tone: 'warn',
      icon: REMOTE_ICON,
    },
    {
      id: 'apps',
      title: 'Connected Apps',
      summary: appsSummary,
      configured: appsConfigured,
      targetStep: 6,
      tone: 'accent',
      icon: APPS_ICON,
    },
  ];

  return (
    <section className="screen-card hub-screen">
      <div className="hub-header">
        <h1 className="wizard-heading">Settings &amp; Connections</h1>
        <p className="wizard-subtitle">
          Jump directly to any area to update credentials, switch AI engines, or connect new apps.
        </p>
      </div>

      <div className="hub-card-list">
        {cards.map((card) => (
          <button
            key={card.id}
            type="button"
            className="hub-card"
            data-configured={card.configured ? 'true' : 'false'}
            onClick={() => openStepFromHub(card.targetStep)}
          >
            <span className="hub-card-icon" data-tone={card.tone}>
              {card.icon}
            </span>
            <span className="hub-card-body">
              <span className="hub-card-title">{card.title}</span>
              <span className="hub-card-summary">{card.summary}</span>
            </span>
            <span className="hub-card-trailing">
              <span
                className="hub-card-dot"
                data-configured={card.configured ? 'true' : 'false'}
                aria-hidden="true"
              />
              <span className="hub-card-chevron">{CHEVRON_ICON}</span>
            </span>
          </button>
        ))}
      </div>
    </section>
  );
}

export default Day2HubView;
