import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import FunnelStep from './FunnelStep';

function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
  return {
    getStatus: vi.fn(),
    verifyDiscord: vi.fn(),
    resolveDiscordChannel: vi.fn(),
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
    listAddons: vi.fn(),
    configureAddon: vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/88' },
    }),
    runTestTurn: vi.fn(),
    provisionClusterHeartbeat: vi.fn(),
    provisionMorningBrief: vi.fn(),
    ...overrides,
  };
}

describe('FunnelStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      apiClient: makeMockClient(),
      status: { mode: 'day2', configured_keys: {} },
      currentStep: 5,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders comparison cards, Tailscale link, and submits auth key with hostname', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/88' },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
    });

    render(<FunnelStep />);

    expect(screen.getByText('Optional · Recommended')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Public Webhooks' })).toBeTruthy();
    expect(screen.getByText('Works without Funnel')).toBeTruthy();
    expect(screen.getByText('Unlocks with Funnel')).toBeTruthy();
    const dnsLink = screen.getByRole('link', { name: 'DNS' });
    expect(dnsLink.getAttribute('href')).toBe('https://login.tailscale.com/admin/dns');
    const aclsLink = screen.getByRole('link', { name: 'Access controls' });
    expect(aclsLink.getAttribute('href')).toBe('https://login.tailscale.com/admin/acls/file');
    const keysLink = screen.getByRole('link', { name: 'Settings → Keys' });
    expect(keysLink.getAttribute('href')).toBe('https://login.tailscale.com/admin/settings/keys');
    expect(screen.getByRole('link', { name: 'HTTPS docs' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/how-to/set-up-https-certificates',
    );
    expect(screen.getByRole('link', { name: 'Funnel docs' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/features/tailscale-funnel',
    );
    expect(screen.getByRole('link', { name: 'Auth keys docs' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/features/access-control/auth-keys',
    );

    // Empty submit shows validation error
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));
    expect(screen.getByRole('alert').textContent).toContain('Enter a Tailscale auth key');
    expect(configureAddon).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: 'EXAMPLE-PLACEHOLDER-TAILSCALE-AUTH-KEY' },
    });
    fireEvent.change(screen.getByLabelText('Funnel Hostname (optional)'), {
      target: { value: 'my-aerial' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByText(/Tailscale Funnel enabled/)).toBeTruthy();
    });

    expect(configureAddon).toHaveBeenCalledWith('tailscale-funnel', {
      secrets: { TAILSCALE_AUTHKEY: 'EXAMPLE-PLACEHOLDER-TAILSCALE-AUTH-KEY' },
      hostname: 'my-aerial',
    });
    expect(
      screen.getByRole('link', { name: 'https://github.com/acme/aerial-config/pull/88' }),
    ).toBeTruthy();
  });

  it('marks funnel skipped and navigates to Step 6 on Skip for now, and Step 4 on Back', () => {
    render(<FunnelStep />);

    fireEvent.click(screen.getByRole('button', { name: 'Skip for now →' }));
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBe('1');
    expect(useWizardStore.getState().currentStep).toBe(6);

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('shows non-blocking info callout on first_boot and handles 503 cleanly', async () => {
    const configureAddon = vi
      .fn()
      .mockRejectedValue(new ApiError(503, 'Infisical not ready'));
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'first_boot', configured_keys: {} },
    });

    render(<FunnelStep />);

    expect(screen.getByText(/Secret storage may still be initializing/)).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: 'EXAMPLE-PLACEHOLDER-EARLY-KEY' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain(
        'Secret storage is still starting up',
      );
    });
  });

  it('hydrates Configured state when TAILSCALE_AUTHKEY is present and supports rotation', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { TAILSCALE_AUTHKEY: true },
      },
    });

    render(<FunnelStep />);

    expect(screen.getByText('Configured')).toBeTruthy();
    expect(screen.getByText('Tailscale Funnel auth key is saved.')).toBeTruthy();
    expect(screen.queryByLabelText('Tailscale Auth Key')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(useWizardStore.getState().currentStep).toBe(6);

    fireEvent.click(screen.getByRole('button', { name: 'Rotate Auth Key' }));
    expect(screen.getByLabelText('Tailscale Auth Key')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByLabelText('Tailscale Auth Key')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '← Back' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('handles non-503 errors, empty hostname, and loading state', async () => {
    let resolveReq!: (v: {
      addon: string;
      mcp_servers: string[];
      callback_urls: string[];
      require_approval_tools: string[];
    }) => void;
    const configureAddon = vi
      .fn()
      .mockRejectedValueOnce(new Error('Invalid auth key'))
      .mockRejectedValueOnce('unexpected failure')
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveReq = resolve;
          }),
      );
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
    });

    render(<FunnelStep />);

    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: 'EXAMPLE-PLACEHOLDER-INVALID-KEY' },
    });
    fireEvent.change(screen.getByLabelText('Funnel Hostname (optional)'), {
      target: { value: '   ' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Invalid auth key');
    });
    expect(configureAddon).toHaveBeenCalledWith('tailscale-funnel', {
      secrets: { TAILSCALE_AUTHKEY: 'EXAMPLE-PLACEHOLDER-INVALID-KEY' },
    });

    // Non-Error rejection fallback
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Unable to enable Tailscale Funnel.');
    });

    // Loading state and success without PR URL
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));
    expect(screen.getByRole('button', { name: 'Enabling...' })).toBeTruthy();
    resolveReq({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
    });
    await waitFor(() => {
      expect(screen.getByText(/Tailscale Funnel enabled/)).toBeTruthy();
    });
  });
});
