import { Button, Card, Heading, Icon, IconBadge, StatusDot, Text } from '@aerial/ui';
import type { ReactNode } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { StatusResponse } from '../api/schemas';
import {
  resolveActiveWebhookProvider,
  useWizardStore,
  type WizardStepId,
} from '../store/wizardStore';

const DISCORD_ICON = <Icon name="chat" size={20} />;

const REPO_ICON = <Icon name="code" size={20} />;

const ENGINE_ICON = <Icon name="brain" size={20} />;

const REMOTE_ICON = <Icon name="link" size={20} />;

const APPS_ICON = <Icon name="package" size={20} />;

const CHEVRON_ICON = <Icon name="chevron-right" size={16} />;

const ENGINE_PROVIDERS: ReadonlyArray<{ key: string; label: string }> = [
  { key: 'GEMINI_HARNESS_API_KEY', label: 'Gemini' },
  { key: 'ANTIGRAVITY_OAUTH_TOKEN', label: 'Antigravity' },
  { key: 'CLAUDE_CODE_OAUTH_TOKEN', label: 'Claude' },
  { key: 'CODEX_AUTH_JSON', label: 'Codex' },
  { key: 'MUSE_AUTH_JSON', label: 'Muse' },
];

const CARD_SHELL_CLASS = 'w-full';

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
  const { status, assistantName, discordChannelName, webhookProvider, openStepFromHub } =
    useWizardStore(
      useShallow((s) => ({
        status: s.status,
        assistantName: s.assistantName,
        discordChannelName: s.discordChannelName,
        webhookProvider: s.webhookProvider,
        openStepFromHub: s.openStepFromHub,
      })),
    );

  const keys = status?.configured_keys ?? {};

  const discordConfigured = Boolean(keys['DISCORD_BOT_TOKEN'] || status?.discord_bot);
  const botHandle = status?.discord_bot?.username ? `@${status.discord_bot.username}` : null;
  const channelLabel = discordChannelName ? `#${discordChannelName}` : null;
  const discordSummary = discordConfigured
    ? [assistantName, botHandle, channelLabel].filter(Boolean).join(', ')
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

  const activeWebhookProvider = resolveActiveWebhookProvider(status, webhookProvider);
  const remoteConfigured = activeWebhookProvider !== null;
  const remoteSummary =
    activeWebhookProvider === 'cloudflared'
      ? 'Cloudflare Tunnel enabled'
      : activeWebhookProvider === 'tailscale'
        ? status?.funnel_fqdn?.trim() || 'Tailscale Funnel enabled'
        : 'Optional — enable public webhooks via Tailscale';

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
    <section aria-labelledby="day2-hub-heading">
      <Card className={CARD_SHELL_CLASS}>
        <div className="flex flex-col gap-1.5">
          <Heading level={1} id="day2-hub-heading" className="mb-3">
            Settings &amp; Connections
          </Heading>
          <Text size="base" tone="muted">
            Jump directly to any area to update credentials, switch AI engines, or connect new apps.
          </Text>
        </div>

        <div className="flex flex-col divide-y divide-border border-t border-border">
          {cards.map((card) => (
            <div key={card.id} className="py-1.5">
              <Button
                variant="ghost"
                size="md"
                touchTarget
                data-configured={card.configured ? 'true' : 'false'}
                onClick={() => openStepFromHub(card.targetStep)}
                className="group h-full w-full min-w-0 flex-row items-center gap-3.5 whitespace-normal text-left"
              >
                <IconBadge tone={card.tone} size="md" aria-hidden="true">
                  {card.icon}
                </IconBadge>
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <Text as="span" size="base" weight="semibold" className="break-words">
                    {card.title}
                  </Text>
                  <Text as="span" tone="muted" truncate>
                    {card.summary}
                  </Text>
                </span>
                <span className="inline-flex shrink-0 items-center gap-2.5">
                  <StatusDot
                    tone={card.configured ? 'ok' : 'neutral'}
                    aria-label={card.configured ? 'Configured' : 'Not configured'}
                    data-configured={card.configured ? 'true' : 'false'}
                  />
                  <span
                    aria-hidden="true"
                    className="inline-flex items-center text-ink-muted transition-transform ease-out group-hover:translate-x-0.5 group-hover:text-accent motion-reduce:transition-none motion-reduce:group-hover:translate-x-0 [[data-motion=reduced]_&]:transition-none [[data-motion=reduced]_&]:group-hover:translate-x-0"
                  >
                    {CHEVRON_ICON}
                  </span>
                </span>
              </Button>
            </div>
          ))}
        </div>
      </Card>
    </section>
  );
}

export default Day2HubView;
