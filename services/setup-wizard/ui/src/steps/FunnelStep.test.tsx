import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import FunnelStep, {
  validateCloudflaredHostname,
  validateTailscaleAuthKey,
} from './FunnelStep';

const VALID_TEST_KEY = ['tskey', 'auth', 'EXAMPLE000000', 'NOTAREALKEY000000'].join('-');
const API_TEST_KEY = ['tskey', 'api', 'EXAMPLE000000', 'NOTAREALKEY'].join('-');
const CLIENT_TEST_KEY = ['tskey', 'client', 'EXAMPLE000000', 'NOTAREALKEY'].join('-');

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
    listAddons: vi.fn(),
    prepullAddons: vi.fn().mockResolvedValue(undefined),
    configureAddon: vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/88' },
    }),
    startGoogleAuth: vi.fn(),
    runTestTurn: vi.fn(),
    provisionClusterHeartbeat: vi.fn(),
    provisionMorningBrief: vi.fn(),
    provisionWeekAhead: vi.fn(),
    provisionProactiveRoutines: vi.fn(),
    getWebhookStatus: vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'aerial-edge.tail1234.ts.net',
      webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
    }),
    syncWebhooks: vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'aerial-edge.tail1234.ts.net',
      webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
    }),
    ...overrides,
  };
}

describe('validateTailscaleAuthKey', () => {
  it('accepts valid tskey-auth keys and rejects wrong key types or malformed values', () => {
    expect(validateTailscaleAuthKey('')).toEqual({ kind: 'empty' });
    expect(validateTailscaleAuthKey(VALID_TEST_KEY)).toEqual({ kind: 'valid' });
    expect(validateTailscaleAuthKey(API_TEST_KEY).kind).toBe('invalid');
    expect(validateTailscaleAuthKey(CLIENT_TEST_KEY).kind).toBe('invalid');
    expect(validateTailscaleAuthKey('not-a-tailscale-key').kind).toBe('invalid');
  });
});

describe('validateCloudflaredHostname', () => {
  it('accepts lowercase FQDNs and rejects bare labels, schemes, paths, and uppercase values', () => {
    expect(validateCloudflaredHostname('')).toEqual({ kind: 'empty' });
    expect(validateCloudflaredHostname('  webhooks.example.com  ')).toEqual({ kind: 'valid' });
    expect(validateCloudflaredHostname('webhooks').kind).toBe('invalid');
    expect(validateCloudflaredHostname('https://webhooks.example.com').kind).toBe('invalid');
    expect(validateCloudflaredHostname('webhooks.example.com/hook').kind).toBe('invalid');
    expect(validateCloudflaredHostname('Webhooks.example.com').kind).toBe('invalid');
  });
});

describe('FunnelStep', () => {
  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      apiClient: makeMockClient(),
      status: { mode: 'day2', configured_keys: {} },
      currentStep: 5,
      funnelPrSkipped: false,
      webhookProvider: null,
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    cleanup();
  });

  it('renders comparison cards, direct Tailscale links, Advanced hostname disclosure, validates key inline, and collapses to a green row on save', async () => {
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

    expect(screen.getByText('Optional — recommended')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Public Webhooks' })).toBeTruthy();
    expect(screen.getByText('Works without Funnel')).toBeTruthy();
    expect(screen.getByText('Unlocks with Funnel')).toBeTruthy();
    expect(screen.getByText('Works without Funnel').closest('[data-variant="recessed"]')).toBeNull();
    expect(screen.getByText('Unlocks with Funnel').closest('[data-variant="recessed"]')).toBeNull();

    // Walkthrough and Advanced hostname disclosure are default-closed and positioned after the Tailscale Auth Key input
    const helpTrigger = screen.getByRole('button', {
      name: 'Need help getting a Tailscale auth key?',
    });
    expect(helpTrigger.getAttribute('aria-expanded')).toBe('false');
    const advancedTrigger = screen.getByRole('button', { name: 'Advanced — aerial-edge' });
    expect(advancedTrigger.getAttribute('aria-expanded')).toBe('false');
    const keyInputEl = screen.getByLabelText('Tailscale Auth Key');
    expect(
      keyInputEl.compareDocumentPosition(helpTrigger) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      helpTrigger.compareDocumentPosition(advancedTrigger) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.click(helpTrigger);
    expect(helpTrigger.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(advancedTrigger);
    expect(advancedTrigger.getAttribute('aria-expanded')).toBe('true');

    const dnsLink = screen.getByRole('link', { name: 'Tailscale DNS' });
    expect(dnsLink.getAttribute('href')).toBe('https://login.tailscale.com/admin/dns');
    const keysLink = screen.getByRole('link', { name: 'Tailscale Keys' });
    expect(keysLink.getAttribute('href')).toBe('https://login.tailscale.com/admin/settings/keys');
    expect(screen.getByRole('link', { name: 'HTTPS guide' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/how-to/set-up-https-certificates',
    );
    expect(screen.getByRole('link', { name: 'Auth keys guide' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/features/access-control/auth-keys',
    );
    expect(screen.getByRole('link', { name: 'Funnel guide' }).getAttribute('href')).toBe(
      'https://tailscale.com/docs/features/tailscale-funnel',
    );

    // Unconfigured and empty shows only Skip for now (no Enable Tailscale Funnel)
    expect(screen.getByRole('button', { name: 'Skip for now' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Enable Tailscale Funnel' })).toBeNull();

    const keyInput = screen.getByLabelText('Tailscale Auth Key') as HTMLInputElement;

    // Direct empty form submit still shows validation error
    fireEvent.submit(keyInput.closest('form')!);
    expect(screen.getByRole('alert').textContent).toContain('Enter a Tailscale auth key');
    expect(configureAddon).not.toHaveBeenCalled();

    // Wrong key type flips to disabled Enable Tailscale Funnel and shows inline error
    fireEvent.change(keyInput, { target: { value: API_TEST_KEY } });
    const keyError = screen.getByRole('alert');
    expect(keyError.textContent).toContain('Tailscale API key');
    expect(keyError.id).toBe('tailscale-authkey-error');
    expect(keyInput.getAttribute('aria-describedby')).toBe('tailscale-authkey-error');
    expect(keyInput.getAttribute('aria-invalid')).toBe('true');
    expect(keyInput.closest('[data-invalid]')).not.toBeNull();
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Enable Tailscale Funnel' }) as HTMLButtonElement).disabled).toBe(true);
    // Direct form submit while invalid is also rejected
    fireEvent.submit(keyInput.closest('form')!);
    expect(configureAddon).not.toHaveBeenCalled();

    // Valid key turns input green inline and enables Enable Tailscale Funnel
    fireEvent.change(keyInput, { target: { value: VALID_TEST_KEY } });
    expect(keyInput.getAttribute('aria-invalid')).toBe('false');
    expect(keyInput.getAttribute('aria-describedby')).toBe('tailscale-authkey-valid');
    expect(document.getElementById('tailscale-authkey-valid')?.textContent).toContain(
      'Auth key format looks good',
    );
    expect(keyInput.closest('[data-invalid]')).toBeNull();
    expect(screen.getByText('Valid format')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Enable Tailscale Funnel' }) as HTMLButtonElement).disabled).toBe(false);

    fireEvent.change(screen.getByLabelText('Funnel Hostname (optional)'), {
      target: { value: 'my-aerial' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
    });

    // Collapses comparison cards, key input, walkthrough, and hostname into a single green row + PR link + Continue
    expect(screen.queryByText('Works without Funnel')).toBeNull();
    expect(screen.queryByText('Unlocks with Funnel')).toBeNull();
    expect(screen.queryByLabelText('Tailscale Auth Key')).toBeNull();
    expect(screen.queryByText('Need help getting a Tailscale auth key?')).toBeNull();
    expect(screen.queryByLabelText('Funnel Hostname (optional)')).toBeNull();
    expect(screen.getByText('my-aerial')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Change' })).toBeTruthy();
    expect(screen.getByText(/Saved — Tailscale Funnel enabled/)).toBeTruthy();
    expect(useWizardStore.getState().status?.configured_keys?.['TAILSCALE_AUTHKEY']).toBe(true);
    expect(configureAddon).toHaveBeenCalledWith('tailscale-funnel', {
      secrets: { TAILSCALE_AUTHKEY: VALID_TEST_KEY },
      hostname: 'my-aerial',
    });
    const prLink = screen.getByRole('link', { name: /View config PR/ });
    expect(prLink.getAttribute('href')).toBe('https://github.com/acme/aerial-config/pull/88');
    expect(screen.getByRole('button', { name: 'Continue' })).toBeTruthy();
  });

  it('marks funnel skipped and navigates to Step 6 on Skip for now, and Step 4 on Back', () => {
    render(<FunnelStep />);

    fireEvent.click(screen.getByRole('button', { name: 'Skip for now' }));
    expect(window.localStorage.getItem('aerial-setup-funnel-skipped')).toBe('1');
    expect(useWizardStore.getState().currentStep).toBe(6);

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(4);
  });

  it('shows non-blocking info callout only when infisical_ready is false and handles 503 cleanly', async () => {
    const configureAddon = vi
      .fn()
      .mockRejectedValue(new ApiError(503, 'Infisical not ready'));
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'first_boot', infisical_ready: true, configured_keys: {} },
    });

    const { rerender } = render(<FunnelStep />);
    expect(screen.queryByText(/Secret storage is still initializing/)).toBeNull();

    useWizardStore.setState({
      status: { mode: 'day2', infisical_ready: false, configured_keys: {} },
    });
    rerender(<FunnelStep />);
    expect(screen.getByText(/Secret storage is still initializing/)).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain(
        'Secret storage is still starting up',
      );
    });
  });

  it('hydrates collapsed green row when TAILSCALE_AUTHKEY is present and supports Change/Cancel editing', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: { TAILSCALE_AUTHKEY: true },
      },
    });

    render(<FunnelStep />);

    expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
    expect(screen.queryByText('Works without Funnel')).toBeNull();
    expect(screen.queryByLabelText('Tailscale Auth Key')).toBeNull();
    expect(screen.queryByText('Need help getting a Tailscale auth key?')).toBeNull();
    expect(screen.queryByText('Optional — recommended')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(useWizardStore.getState().currentStep).toBe(6);

    // Clicking Change opens the auth key editor with Save Auth Key + Cancel
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    const keyInput = screen.getByLabelText('Tailscale Auth Key') as HTMLInputElement;
    expect(keyInput.value).toBe('');
    expect(screen.queryByText('Works without Funnel')).toBeNull();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save Auth Key' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Skip for now' })).toBeNull();

    fireEvent.change(keyInput, { target: { value: VALID_TEST_KEY } });
    expect(screen.getByText(/click Save Auth Key to save/)).toBeTruthy();

    // Clicking Cancel collapses cleanly back to the green row + Continue
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
    expect(screen.queryByLabelText('Tailscale Auth Key')).toBeNull();
    expect(screen.getByRole('button', { name: 'Continue' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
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
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.change(screen.getByLabelText('Funnel Hostname (optional)'), {
      target: { value: '   ' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Invalid auth key');
    });
    expect(configureAddon).toHaveBeenCalledWith('tailscale-funnel', {
      secrets: { TAILSCALE_AUTHKEY: VALID_TEST_KEY },
    });

    // Non-Error rejection fallback
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Unable to enable Tailscale Funnel.');
    });

    // Loading state and success without PR URL
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));
    expect(screen.getByRole('button', { name: 'Enabling…' })).toBeTruthy();
    resolveReq({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
    });
    await waitFor(() => {
      expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
    });
    expect(screen.queryByText(/Saved — Tailscale Funnel enabled/)).toBeNull();
  });

  it('calls read-only getWebhookStatus on mount when saved and never auto-POSTs when already wired', async () => {
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'aerial-edge.tail1234.ts.net',
      webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
      synapse_sync_pending: true,
    });
    const syncWebhooks = vi.fn();
    useWizardStore.setState({
      apiClient: makeMockClient({ getWebhookStatus, syncWebhooks }),
      status: { mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true } },
    });

    render(<FunnelStep />);

    await waitFor(() => {
      expect(screen.getByText('https://aerial-edge.tail1234.ts.net/webhooks/github')).toBeTruthy();
    });
    expect(screen.getByText('Deliveries will verify within ~1 minute.')).toBeTruthy();
    expect(getWebhookStatus).toHaveBeenCalledTimes(1);
    expect(syncWebhooks).not.toHaveBeenCalled();
  });

  it('auto-POSTs syncWebhooks when Funnel is ready and webhook is not yet wired', async () => {
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'waiting_for_funnel',
      funnel_ready: true,
      current_url: 'https://hooks.custom.example/github',
      github_wired: false,
      github_events_configured: true,
    });
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ getWebhookStatus, syncWebhooks }),
      status: { mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true } },
    });

    render(<FunnelStep />);

    await waitFor(() => {
      expect(screen.getByText('https://aerial-edge.tail1234.ts.net/webhooks/github')).toBeTruthy();
    });
    expect(syncWebhooks).toHaveBeenCalledTimes(1);
  });

  it('shows needs_events link for legacy GitHub App', async () => {
    const getWebhookStatus = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      webhook_url: 'https://aerial-edge.tail1234.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: false,
      github_app_settings_url: 'https://github.com/settings/apps/my-aerial',
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ getWebhookStatus }),
      status: { mode: 'day2', configured_keys: { TAILSCALE_AUTHKEY: true } },
    });

    render(<FunnelStep />);

    await waitFor(() => {
      const link = screen.getByRole('link', { name: /Open GitHub App webhook settings/ });
      expect(link.getAttribute('href')).toBe('https://github.com/settings/apps/my-aerial');
    });
  });

  it('displays html_url PR merge link on Day-2 PR and hides link on direct_commit', async () => {
    const configureAddon = vi
      .fn()
      .mockResolvedValueOnce({
        addon: 'tailscale-funnel',
        mcp_servers: [],
        callback_urls: [],
        require_approval_tools: [],
        pr: {
          number: 91,
          html_url: 'https://github.com/acme/aerial-config/pull/91',
          direct_commit: false,
        },
      })
      .mockResolvedValueOnce({
        addon: 'tailscale-funnel',
        mcp_servers: [],
        callback_urls: [],
        require_approval_tools: [],
        pr: {
          number: 92,
          html_url: 'https://github.com/acme/aerial-config/pull/92',
          direct_commit: true,
        },
      });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
    });

    const { unmount } = render(<FunnelStep />);
    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByText(/Approve the settings update to bring your public address online/)).toBeTruthy();
    });
    const prLink = screen.getByRole('link', { name: /View config PR/ });
    expect(prLink.getAttribute('href')).toBe('https://github.com/acme/aerial-config/pull/91');
    unmount();

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'first_boot', configured_keys: {} },
    });
    render(<FunnelStep />);
    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByText('Tailscale Funnel enabled')).toBeTruthy();
    });
    expect(screen.queryByText(/Your public webhook endpoint will come online automatically/)).toBeNull();
    expect(screen.queryByText(/Saved — Tailscale Funnel enabled/)).toBeNull();
    expect(screen.queryByRole('link', { name: /View config PR/ })).toBeNull();
  });

  it('displays a warning and skips webhook sync polling when pr_skipped is true', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr_skipped: true,
    });
    const getWebhookStatus = vi.fn();
    const syncWebhooks = vi.fn();
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon, getWebhookStatus, syncWebhooks }),
      status: { mode: 'day2', configured_keys: {} },
    });

    render(<FunnelStep />);
    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Tailscale Funnel' }));

    await waitFor(() => {
      expect(screen.getByText(/automatic repository setup was skipped/)).toBeTruthy();
    });
    expect(screen.queryByText(/will come online automatically/)).toBeNull();
    expect(screen.queryByText(/Setting up your secure web address/)).toBeNull();
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();
    expect(useWizardStore.getState().funnelPrSkipped).toBe(true);
  });

  it('persists custom Funnel hostname in localStorage across remounts', () => {
    const { unmount } = render(<FunnelStep />);
    fireEvent.change(screen.getByLabelText('Funnel Hostname (optional)'), {
      target: { value: 'my-custom-edge' },
    });
    expect(window.localStorage.getItem('aerial-setup-funnel-hostname')).toBe('my-custom-edge');
    unmount();

    render(<FunnelStep />);
    const input = screen.getByLabelText('Funnel Hostname (optional)') as HTMLInputElement;
    expect(input.value).toBe('my-custom-edge');
    expect(screen.getByText('Advanced — my-custom-edge')).toBeTruthy();

    fireEvent.change(input, { target: { value: '   ' } });
    expect(window.localStorage.getItem('aerial-setup-funnel-hostname')).toBeNull();
  });

  it('polls refreshStatus while infisical_ready is false, pauses when hidden, and stops when infisical_ready flips to true', async () => {
    const getStatus = vi
      .fn()
      .mockResolvedValueOnce({ mode: 'first_boot', infisical_ready: false, configured_keys: {} })
      .mockResolvedValueOnce({ mode: 'first_boot', infisical_ready: false, configured_keys: {} })
      .mockResolvedValueOnce({ mode: 'first_boot', infisical_ready: false, configured_keys: {} })
      .mockResolvedValueOnce({ mode: 'first_boot', infisical_ready: true, configured_keys: {} });

    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      status: { mode: 'first_boot', infisical_ready: false, configured_keys: {} },
    });

    vi.useFakeTimers();
    render(<FunnelStep />);
    expect(screen.getByText(/Secret storage is still initializing/)).toBeTruthy();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(getStatus).toHaveBeenCalledTimes(1);

    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).toHaveBeenCalledTimes(1);

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(getStatus).toHaveBeenCalledTimes(2);

    // Firing visibilitychange while already visible does not duplicate the interval
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(getStatus).toHaveBeenCalledTimes(3);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(getStatus).toHaveBeenCalledTimes(4);
    expect(screen.queryByText(/Secret storage is still initializing/)).toBeNull();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).toHaveBeenCalledTimes(4);
  });

  it('does not start polling while mounted with document.hidden true until visible', async () => {
    const getStatus = vi
      .fn()
      .mockResolvedValue({ mode: 'first_boot', infisical_ready: true, configured_keys: {} });

    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      status: { mode: 'first_boot', infisical_ready: false, configured_keys: {} },
    });

    vi.useFakeTimers();
    render(<FunnelStep />);

    // Staying hidden keeps polling paused even across repeated hidden visibility events
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(getStatus).not.toHaveBeenCalled();

    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(getStatus).toHaveBeenCalledTimes(1);
  });

  it('switches to Cloudflare Tunnel, validates inputs, submits token and hostname, and skips Tailscale webhook sync', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'cloudflared',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { html_url: 'https://github.com/acme/aerial-config/pull/99', direct_commit: false },
    });
    const getWebhookStatus = vi.fn();
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon, getWebhookStatus }),
      status: { mode: 'day2', configured_keys: {} },
    });

    render(<FunnelStep />);

    const tsBtn = screen.getByRole('button', { name: 'Tailscale Funnel' });
    const cfBtn = screen.getByRole('button', { name: 'Cloudflare Tunnel' });
    expect(tsBtn.getAttribute('aria-pressed')).toBe('true');
    expect(cfBtn.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(cfBtn);
    expect(tsBtn.getAttribute('aria-pressed')).toBe('false');
    expect(cfBtn.getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByText('Works without Funnel')).toBeNull();
    expect(screen.getByLabelText('Cloudflare Tunnel Token')).toBeTruthy();
    expect(screen.getByLabelText('Public Webhook Hostname')).toBeTruthy();

    const tokenInput = screen.getByLabelText('Cloudflare Tunnel Token') as HTMLInputElement;
    const hostInput = screen.getByLabelText('Public Webhook Hostname') as HTMLInputElement;

    // Empty submit rejects cleanly.
    fireEvent.submit(tokenInput.closest('form')!);
    expect(screen.getByRole('alert').textContent).toContain('Enter a Cloudflare Tunnel token');

    // Token without hostname prompts for hostname.
    fireEvent.change(tokenInput, { target: { value: 'cf-token-example' } });
    fireEvent.submit(tokenInput.closest('form')!);
    expect(screen.getByRole('alert').textContent).toContain('Enter a public webhook hostname');

    // Invalid hostname shows inline alert and disables submit.
    fireEvent.change(hostInput, { target: { value: 'https://bad' } });
    const hostError = screen.getByRole('alert');
    expect(hostError.textContent).toContain('lowercase public hostname');
    expect(hostError.id).toBe('cloudflared-hostname-error');
    expect(hostInput.getAttribute('aria-describedby')).toBe('cloudflared-hostname-error');
    expect(
      (screen.getByRole('button', { name: 'Enable Cloudflare Tunnel' }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);

    // Valid token and hostname submit to /api/addons/cloudflared and collapse cleanly.
    fireEvent.change(hostInput, { target: { value: 'webhooks.example.com' } });
    expect(window.localStorage.getItem('aerial-setup-cloudflared-hostname')).toBe(
      'webhooks.example.com',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Enable Cloudflare Tunnel' }));

    await waitFor(() => {
      expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    });
    expect(screen.getByText('webhooks.example.com')).toBeTruthy();
    expect(configureAddon).toHaveBeenCalledWith('cloudflared', {
      secrets: { CLOUDFLARED_TUNNEL_TOKEN: 'cf-token-example' },
      hostname: 'webhooks.example.com',
    });
    expect(useWizardStore.getState().status?.configured_keys?.['CLOUDFLARED_TUNNEL_TOKEN']).toBe(
      true,
    );
    expect(screen.getByRole('link', { name: /View config PR/ }).getAttribute('href')).toBe(
      'https://github.com/acme/aerial-config/pull/99',
    );
    expect(screen.getByText(/does not auto-update GitHub webhooks/)).toBeTruthy();
    expect(screen.getByText('https://webhooks.example.com/webhooks/github')).toBeTruthy();
    expect(getWebhookStatus).not.toHaveBeenCalled();
  });

  it('hydrates collapsed Cloudflare Tunnel row when CLOUDFLARED_TUNNEL_TOKEN is configured and supports Change/Cancel', () => {
    window.localStorage.setItem('aerial-setup-cloudflared-hostname', 'hooks.example.com');
    const getWebhookStatus = vi.fn();
    useWizardStore.setState({
      apiClient: makeMockClient({ getWebhookStatus }),
      status: {
        mode: 'day2',
        configured_keys: { CLOUDFLARED_TUNNEL_TOKEN: true },
      },
    });

    render(<FunnelStep />);

    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    expect(screen.getByText('hooks.example.com')).toBeTruthy();
    expect(getWebhookStatus).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    expect(screen.getByRole('button', { name: 'Cloudflare Tunnel' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: 'Save Tunnel Token' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
  });

  it('handles Cloudflare Tunnel 503, non-Error rejections, and pr_skipped cleanly', async () => {
    const configureAddon = vi
      .fn()
      .mockRejectedValueOnce(new ApiError(503, 'Infisical not ready'))
      .mockRejectedValueOnce('boom')
      .mockResolvedValueOnce({
        addon: 'cloudflared',
        mcp_servers: [],
        callback_urls: [],
        require_approval_tools: [],
        pr_skipped: true,
      });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
    });

    render(<FunnelStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Cloudflare Tunnel' }));
    fireEvent.change(screen.getByLabelText('Cloudflare Tunnel Token'), {
      target: { value: 'cf-token-example' },
    });
    fireEvent.change(screen.getByLabelText('Public Webhook Hostname'), {
      target: { value: 'webhooks.example.com' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Enable Cloudflare Tunnel' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain(
        'Secret storage is still starting up',
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Enable Cloudflare Tunnel' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain(
        'Unable to enable Cloudflare Tunnel.',
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Enable Cloudflare Tunnel' }));
    await waitFor(() => {
      expect(screen.getByText(/Tunnel token saved, though automatic repository setup was skipped/)).toBeTruthy();
    });
    expect(useWizardStore.getState().funnelPrSkipped).toBe(true);
  });

  it('defaults to Cloudflare Tunnel without calling Tailscale webhook sync when both providers are configured', async () => {
    window.localStorage.setItem('aerial-setup-cloudflared-hostname', 'hooks.example.com');
    const getWebhookStatus = vi.fn();
    const syncWebhooks = vi.fn().mockResolvedValue({
      status: 'wired',
      funnel_ready: true,
      funnel_fqdn: 'aerial-edge.tail123.ts.net',
      webhook_url: 'https://aerial-edge.tail123.ts.net/webhooks/github',
      github_wired: true,
      github_events_configured: true,
    });
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'tailscale-funnel',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
      pr: { direct_commit: true },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon, getWebhookStatus, syncWebhooks }),
      status: {
        mode: 'day2',
        funnel_fqdn: 'aerial-edge.tail123.ts.net',
        configured_keys: {
          TAILSCALE_AUTHKEY: true,
          CLOUDFLARED_TUNNEL_TOKEN: true,
        },
      },
    });

    render(<FunnelStep />);

    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    expect(screen.getByText('hooks.example.com')).toBeTruthy();
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();

    // Switching tabs and cancelling keeps Cloudflare active without calling Tailscale sync.
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Tailscale Funnel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByText('Cloudflare Tunnel enabled')).toBeTruthy();
    expect(getWebhookStatus).not.toHaveBeenCalled();
    expect(syncWebhooks).not.toHaveBeenCalled();

    // Explicitly saving Tailscale Funnel still rewires the webhook.
    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Tailscale Funnel' }));
    fireEvent.change(screen.getByLabelText('Tailscale Auth Key'), {
      target: { value: VALID_TEST_KEY },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save Auth Key' }));

    await waitFor(() => {
      expect(syncWebhooks).toHaveBeenCalledTimes(1);
    });
    expect(useWizardStore.getState().webhookProvider).toBe('tailscale');
    expect(configureAddon).toHaveBeenCalledWith('tailscale-funnel', {
      secrets: { TAILSCALE_AUTHKEY: VALID_TEST_KEY },
      hostname: 'aerial-edge',
    });
  });
});
