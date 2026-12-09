import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import AddonsPickerStep, { isAddonConfigured } from './AddonsPickerStep';

function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
  return {
    getStatus: vi.fn(),
    verifyDiscord: vi.fn(),
    createGitHubManifest: vi.fn(),
    getGitHubInstallations: vi.fn(),
    bootstrap: vi.fn(),
    saveIdentity: vi.fn(),
    listEngines: vi.fn(),
    saveEngineAuth: vi.fn(),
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
      ],
    }),
    configureAddon: vi.fn(),
    runTestTurn: vi.fn(),
    provisionClusterHeartbeat: vi.fn(),
    provisionMorningBrief: vi.fn(),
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
          GOOGLE_OAUTH_CLIENT_ID: true,
          BSKY_MAIN_APP_PASSWORD: true,
          HA_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
        },
        oauth_status: {
          providers: {
            x: { connected: true },
          },
        },
      },
      selectedAddons: [],
      currentStep: 5,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('loads available addons and shows configured badges', async () => {
    render(<AddonsPickerStep />);

    expect(screen.getByText('Loading available integrations...')).toBeTruthy();

    await waitFor(() => {
      expect(screen.getByText('Google Workspace')).toBeTruthy();
    });

    expect(screen.getByText('Bluesky')).toBeTruthy();
    expect(screen.getByText('X (Twitter)')).toBeTruthy();
    expect(screen.getByText('Home Assistant')).toBeTruthy();
    expect(screen.getByText('Cloudflare')).toBeTruthy();
    expect(screen.getByText('Add your own')).toBeTruthy();
    expect(screen.getByText(/you can change this at any time/i)).toBeTruthy();
    expect(screen.getAllByText('Configured')).toHaveLength(5);
  });

  it('toggles addon selection and navigates to configure or skip', async () => {
    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Google Workspace')).toBeTruthy();
    });

    const configureBtn = screen.getByRole('button', { name: 'Continue →' });
    expect((configureBtn as HTMLButtonElement).disabled).toBe(true);

    const googleCard = screen.getByRole('button', { name: /Google Workspace/ });
    fireEvent.click(googleCard);
    expect(useWizardStore.getState().selectedAddons).toEqual(['google']);
    expect((configureBtn as HTMLButtonElement).disabled).toBe(false);

    // Toggle off
    fireEvent.click(googleCard);
    expect(useWizardStore.getState().selectedAddons).toEqual([]);

    // Toggle two on plus custom tile and proceed
    fireEvent.click(googleCard);
    fireEvent.click(screen.getByRole('button', { name: /Bluesky/ }));
    fireEvent.click(screen.getByRole('button', { name: /Add your own/ }));
    expect(useWizardStore.getState().selectedAddons).toEqual(['google', 'bluesky', 'custom']);

    fireEvent.click(configureBtn);
    expect(useWizardStore.getState().currentStep).toBe(6);
  });

  it('supports Skip to Finish and Back navigation', async () => {
    render(<AddonsPickerStep />);
    await waitFor(() => {
      expect(screen.getByText('Cloudflare')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Skip for now' }));
    expect(useWizardStore.getState().currentStep).toBe(7);

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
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
  });
});
