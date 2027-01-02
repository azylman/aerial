import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import xIcon from '../assets/icons/x.svg';
import { useWizardStore } from '../store/wizardStore';
import AddonsPickerStep, { isAddonConfigured } from './AddonsPickerStep';

function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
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
    listAddons: vi.fn().mockResolvedValue({
      addons: [
        { name: 'google', display_name: 'Google Workspace', multi_account: false },
        { name: 'bluesky', display_name: 'Bluesky', multi_account: true },
        { name: 'x', display_name: 'X (Twitter)', multi_account: true },
        { name: 'homeassistant', display_name: 'Home Assistant', multi_account: false },
        { name: 'cloudflare', display_name: 'Cloudflare', multi_account: false },
        { name: 'twilio', display_name: 'Twilio', multi_account: false },
      ],
    }),
    configureAddon: vi.fn(),
    prepullAddons: vi.fn().mockResolvedValue(undefined),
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

describe('AddonsPickerStep', () => {
  beforeEach(() => {
    useWizardStore.setState({
      apiClient: makeMockClient(),
      status: {
        mode: 'day2',
        configured_keys: {
          GOOGLE_OAUTH_CLIENT_SECRET: true,
          BSKY_MAIN_APP_PASSWORD: true,
          HA_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
          TWILIO_AUTH_TOKEN: true,
        },
        oauth_status: {
          providers: {
            x: { connected: true },
          },
        },
      },
      selectedAddons: [],
      assistantName: 'Suletta',
      currentStep: 6,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('loads available addons, refreshes status on mount, and shows configured badges', async () => {
    const getStatus = vi.fn().mockResolvedValue({
      mode: 'day2',
      funnel_fqdn: 'fresh.tail123.ts.net',
      configured_keys: {
        GOOGLE_OAUTH_CLIENT_SECRET: true,
        BSKY_MAIN_APP_PASSWORD: true,
        HA_TOKEN: true,
        CLOUDFLARE_MCP_TOKEN: true,
        TWILIO_AUTH_TOKEN: true,
      },
      oauth_status: {
        providers: {
          x: { connected: true },
        },
      },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      savedAddons: {},
    });
    render(<AddonsPickerStep />);

    expect(screen.getByText('Loading available integrations…')).toBeTruthy();
    expect(screen.getByRole('status').getAttribute('aria-busy')).toBe('true');

    await waitFor(() => {
      expect(screen.getByText('Google Workspace')).toBeTruthy();
    });

    await waitFor(() => {
      expect(useWizardStore.getState().status?.funnel_fqdn).toBe('fresh.tail123.ts.net');
    });
    expect(getStatus).toHaveBeenCalledTimes(1);

    expect(screen.getByText('Bluesky')).toBeTruthy();
    expect(screen.getByText('X (Twitter)')).toBeTruthy();
    expect(screen.getByText('Home Assistant')).toBeTruthy();
    expect(screen.getByText('Cloudflare')).toBeTruthy();
    expect(screen.getByText('Twilio')).toBeTruthy();
    expect(screen.getByText('Phone calls & SMS')).toBeTruthy();
    expect(screen.getByText('Add your own')).toBeTruthy();
    expect(
      screen.getByText(/you can change this at any time, or ask Suletta to set it up for you when we finish/i),
    ).toBeTruthy();
    expect(screen.getAllByText('Configured')).toHaveLength(6);

    const xTile = screen.getByRole('button', { name: /X \(Twitter\)/ });
    const xImg = xTile.querySelector('img');
    expect(xImg?.getAttribute('src')).toBe(xIcon);
  });

  it('shows Configured badges for Bluesky and Twilio from savedAddons even when /api/status omits their keys', async () => {
    const getStatus = vi.fn().mockResolvedValue({
      mode: 'day2',
      configured_keys: {
        GOOGLE_OAUTH_CLIENT_SECRET: true,
        X_OAUTH_CLIENT_SECRET: true,
        HA_TOKEN: true,
        CLOUDFLARE_MCP_TOKEN: true,
      },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      status: {
        mode: 'day2',
        configured_keys: {
          GOOGLE_OAUTH_CLIENT_SECRET: true,
          X_OAUTH_CLIENT_SECRET: true,
          HA_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
        },
      },
      savedAddons: {
        bluesky: true,
        twilio: true,
      },
    });

    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Twilio')).toBeTruthy();
    });
    await waitFor(() => {
      expect(getStatus).toHaveBeenCalledTimes(1);
    });
    expect(screen.getAllByText('Configured')).toHaveLength(6);
  });

  it('toggles addon selection and updates the single forward CTA label', async () => {
    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Google Workspace')).toBeTruthy();
    });

    expect(screen.getByRole('button', { name: 'Skip for now' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Continue/ })).toBeNull();

    const googleCard = screen.getByRole('button', { name: /Google Workspace/ });
    expect(googleCard.getAttribute('aria-pressed')).toBe('false');
    expect(googleCard.closest('[data-variant="default"]')?.querySelector('[data-variant="recessed"]')).toBeNull();
    expect(screen.getByRole('separator')).toBeTruthy();

    fireEvent.click(googleCard);
    expect(googleCard.getAttribute('aria-pressed')).toBe('true');
    expect(googleCard.querySelector('[data-slot="icon"][data-name="check"]')).toBeNull();
    expect(useWizardStore.getState().selectedAddons).toEqual(['google']);
    expect(screen.getByRole('button', { name: 'Connect 1 app' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();

    // Toggle off -> back to Skip for now
    fireEvent.click(googleCard);
    expect(googleCard.getAttribute('aria-pressed')).toBe('false');
    expect(useWizardStore.getState().selectedAddons).toEqual([]);
    expect(screen.getByRole('button', { name: 'Skip for now' })).toBeTruthy();

    // Toggle two on plus custom tile and proceed
    fireEvent.click(googleCard);
    fireEvent.click(screen.getByRole('button', { name: /Bluesky/ }));
    expect(screen.getByRole('button', { name: 'Connect 2 apps' })).toBeTruthy();
    const customTile = screen.getByRole('button', { name: /Add your own/ });
    fireEvent.click(customTile);
    expect(customTile.getAttribute('aria-pressed')).toBe('true');
    expect(customTile.querySelector('[data-slot="icon"][data-name="check"]')).toBeNull();
    expect(useWizardStore.getState().selectedAddons).toEqual(['google', 'bluesky', 'custom']);

    const connectBtn = screen.getByRole('button', { name: 'Connect 3 apps' });
    fireEvent.click(connectBtn);
    expect(useWizardStore.getState().currentStep).toBe(7);
  });

  it('supports Skip to Finish and Back navigation', async () => {
    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Cloudflare')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Skip for now' }));
    expect(useWizardStore.getState().currentStep).toBe(8);

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(5);
  });

  it('renders error banner when loading addons fails', async () => {
    useWizardStore.setState({
      apiClient: makeMockClient({
        listAddons: vi.fn().mockRejectedValue(new Error('Catalog unavailable')),
      }),
    });

    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Catalog unavailable');
    });
  });

  it('evaluates isAddonConfigured helper accurately', () => {
    expect(isAddonConfigured('google', null)).toBe(false);
    expect(
      isAddonConfigured('google', {
        mode: 'first_boot',
        oauth_status: { google: { configured: true } },
      }),
    ).toBe(true);
    expect(isAddonConfigured('unknown', { mode: 'day2' })).toBe(false);
    expect(isAddonConfigured('x', { mode: 'day2', oauth_status: { x: { connected: true } } })).toBe(true);
    expect(isAddonConfigured('x', { mode: 'day2', oauth_status: { providers: { x: { configured: false } } } })).toBe(false);
    expect(isAddonConfigured('twilio', { mode: 'day2', configured_keys: { TWILIO_AUTH_TOKEN: true } })).toBe(true);
    expect(isAddonConfigured('twilio', { mode: 'day2', configured_keys: {} })).toBe(false);
    expect(isAddonConfigured('bluesky', { mode: 'day2', configured_keys: {} }, { bluesky: true })).toBe(true);
    expect(isAddonConfigured('twilio', null, { twilio: true })).toBe(true);
    expect(isAddonConfigured('google', { mode: 'day2', google_oauth_connected: true })).toBe(true);
    expect(
      isAddonConfigured('x', {
        mode: 'day2',
        oauth_status: { providers: [{ provider: 'x', account: 'main', connected: true }] },
      }),
    ).toBe(true);
    expect(
      isAddonConfigured('x', {
        mode: 'day2',
        oauth_status: { providers: [{ provider: 'x', account: 'main', connected: false }] },
      }),
    ).toBe(false);
  });

  it('fires prepullAddons without blocking navigation when non-google connectors are selected', async () => {
    const prepullAddons = vi.fn().mockRejectedValue(new Error('network blip'));
    useWizardStore.setState({
      apiClient: makeMockClient({ prepullAddons }),
      selectedAddons: ['bluesky', 'twilio'],
      currentStep: 6,
    });

    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Bluesky')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect 2 apps' }));
    expect(prepullAddons).toHaveBeenCalledWith(['bluesky', 'twilio']);
    expect(useWizardStore.getState().currentStep).toBe(7);
  });

  it('does not call prepullAddons when skipping with no selected addons', async () => {
    const prepullAddons = vi.fn().mockResolvedValue(undefined);
    useWizardStore.setState({
      apiClient: makeMockClient({ prepullAddons }),
      selectedAddons: [],
      currentStep: 6,
    });

    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Bluesky')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Skip for now' }));
    expect(prepullAddons).not.toHaveBeenCalled();
    expect(useWizardStore.getState().currentStep).toBe(8);
  });

  it('uses fallback subtitle, icon, and assistant name for unknown addons and blank names', async () => {
    useWizardStore.setState({
      assistantName: '   ',
      apiClient: makeMockClient({
        listAddons: vi.fn().mockResolvedValue({
          addons: [{ name: 'notion', display_name: 'Notion', multi_account: false }],
        }),
      }),
    });

    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Notion')).toBeTruthy();
    });
    expect(screen.getByText('Integration')).toBeTruthy();
    expect(screen.getByText(/ask Aerial to set it up/i)).toBeTruthy();
  });
});
