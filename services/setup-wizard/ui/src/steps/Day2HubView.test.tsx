import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { deriveConfiguredProviders, deriveConnectedApps, Day2HubView } from './Day2HubView';
import { useWizardStore } from '../store/wizardStore';

describe('Day2HubView', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.history.replaceState(null, '', '/setup/');
    useWizardStore.setState({
      view: { kind: 'ready' },
      activeView: 'hub',
      currentStep: 1,
      assistantName: 'Aerial',
      discordChannelName: 'general',
      webhookProvider: null,
      status: {
        mode: 'day2',
        mode_info: {
          mode: 'day2',
          has_git_repository: true,
          config_repo_url: 'https://github.com/octocat/aerial-config.git',
        },
        discord_bot: {
          id: '123',
          username: 'aerial_bot',
        },
        funnel_fqdn: 'aerial.tail123.ts.net',
        google_oauth_connected: true,
        configured_keys: {
          DISCORD_BOT_TOKEN: true,
          GITHUB_APP_PRIVATE_KEY: true,
          GEMINI_HARNESS_API_KEY: true,
          CLAUDE_CODE_OAUTH_TOKEN: true,
          TAILSCALE_AUTHKEY: true,
          HA_TOKEN: true,
          BLUESKY_APP_PASSWORD: true,
          X_OAUTH_CLIENT_SECRET: true,
          TWILIO_AUTH_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
        },
      },
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders Settings & Connections cards with derived summaries and zero internal jargon', () => {
    const { container } = render(<Day2HubView />);

    expect(screen.getByRole('region', { name: 'Settings & Connections' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Settings & Connections' })).toBeTruthy();
    expect(container.textContent).not.toMatch(/Day-2|First-Boot|GEMINI_HARNESS_API_KEY/i);
    expect(screen.getAllByRole('img', { name: 'Configured' }).length).toBe(5);

    expect(screen.getByText('Assistant & Discord')).toBeTruthy();
    expect(screen.getByText('Aerial · @aerial_bot · #general')).toBeTruthy();

    expect(screen.getByText('GitHub Repository')).toBeTruthy();
    expect(screen.getByText('octocat/aerial-config')).toBeTruthy();

    expect(screen.getByText('AI Engine')).toBeTruthy();
    expect(screen.getByText('Gemini, Claude')).toBeTruthy();

    expect(screen.getByText('Remote Access')).toBeTruthy();
    expect(screen.getByText('aerial.tail123.ts.net')).toBeTruthy();

    expect(screen.getByText('Connected Apps')).toBeTruthy();
    expect(screen.getByText('Google, Home Assistant, Bluesky, X, Phone, Cloudflare')).toBeTruthy();
  });

  it('jumps to the corresponding step when each hub card is clicked', () => {
    render(<Day2HubView />);

    const targets: Array<{ label: RegExp; expectedStep: number }> = [
      { label: /Assistant & Discord/i, expectedStep: 2 },
      { label: /GitHub Repository/i, expectedStep: 3 },
      { label: /AI Engine/i, expectedStep: 4 },
      { label: /Remote Access/i, expectedStep: 5 },
      { label: /Connected Apps/i, expectedStep: 6 },
    ];

    for (const { label, expectedStep } of targets) {
      fireEvent.click(screen.getByRole('button', { name: label }));
      const state = useWizardStore.getState();
      expect(state.activeView).toBe('step');
      expect(state.currentStep).toBe(expectedStep);
      expect(window.location.search).toBe(`?step=${expectedStep}`);
    }
  });

  it('renders unconfigured fallback summaries cleanly when optional services are absent', () => {
    useWizardStore.setState({
      discordChannelName: '',
      status: {
        mode: 'day2',
        configured_keys: {},
      },
    });

    render(<Day2HubView />);

    expect(screen.getByText('Connect your Discord bot and default channel')).toBeTruthy();
    expect(screen.getByText('Connect your GitHub configuration repository')).toBeTruthy();
    expect(screen.getByText('Choose and authenticate an AI engine')).toBeTruthy();
    expect(screen.getByText('Optional · Enable public webhooks via Tailscale')).toBeTruthy();
    expect(screen.getByText('Google, Home Assistant, Bluesky, X, Phone, Cloudflare')).toBeTruthy();
  });

  it('renders configured repo and Tailscale fallbacks when URLs are omitted', () => {
    useWizardStore.setState({
      discordChannelName: '',
      status: {
        mode: 'day2',
        configured_keys: {
          GITHUB_APP_PRIVATE_KEY: true,
          TAILSCALE_AUTHKEY: true,
        },
      },
    });

    render(<Day2HubView />);

    expect(screen.getByText('Configuration repository connected')).toBeTruthy();
    expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
  });

  it('marks Remote Access configured with Cloudflare Tunnel summary when CLOUDFLARED_TUNNEL_TOKEN is set', () => {
    useWizardStore.setState({
      discordChannelName: '',
      status: {
        mode: 'day2',
        configured_keys: {
          CLOUDFLARED_TUNNEL_TOKEN: true,
        },
      },
    });

    render(<Day2HubView />);

    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    const remoteBtn = screen.getByRole('button', { name: /Remote Access/i });
    expect(remoteBtn.getAttribute('data-configured')).toBe('true');
  });

  it('shows Cloudflare Tunnel when both providers are configured and switches back when Tailscale is chosen', () => {
    useWizardStore.setState({
      discordChannelName: '',
      webhookProvider: null,
      status: {
        mode: 'day2',
        funnel_fqdn: 'aerial.tail123.ts.net',
        configured_keys: {
          TAILSCALE_AUTHKEY: true,
          CLOUDFLARED_TUNNEL_TOKEN: true,
        },
      },
    });

    const { rerender } = render(<Day2HubView />);
    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    expect(screen.queryByText('aerial.tail123.ts.net')).toBeNull();

    useWizardStore.setState({ webhookProvider: 'tailscale' });
    rerender(<Day2HubView />);
    expect(screen.getByText('aerial.tail123.ts.net')).toBeTruthy();
  });

  it('derives providers and connected apps from configured_keys safely', () => {
    expect(deriveConfiguredProviders(undefined)).toEqual([]);
    expect(
      deriveConfiguredProviders({
        ANTIGRAVITY_OAUTH_TOKEN: true,
        CODEX_AUTH_JSON: true,
        MUSE_AUTH_JSON: true,
      }),
    ).toEqual(['Antigravity', 'Codex', 'Muse']);

    expect(deriveConnectedApps(null)).toEqual([]);
    expect(
      deriveConnectedApps({
        mode: 'day2',
        configured_keys: {
          BSKY_CUSTOM_KEY: true,
          TWILIO_ACCOUNT_SID: true,
        },
      }),
    ).toEqual(['Bluesky', 'Phone']);
  });
});
