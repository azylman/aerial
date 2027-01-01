import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import AddonConfigStep, {
  getAddonProgressionBlocker,
  isXOAuthAccountConnected,
  isXOAuthAccountRegistered,
} from './AddonConfigStep';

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

describe('AddonConfigStep', () => {
  const realRefreshStatus = useWizardStore.getState().refreshStatus;

  beforeEach(() => {
    window.localStorage.clear();
    useWizardStore.setState({
      apiClient: makeMockClient(),
      refreshStatus: realRefreshStatus,
      status: { mode: 'day2', oauth_status_error: 'OAuth proxy unreachable' },
      selectedAddons: ['google', 'bluesky'],
      addonQueueIndex: 0,
      addonDrafts: {},
      currentStep: 7,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders empty queue state when no addons are selected', () => {
    useWizardStore.setState({ selectedAddons: [] });
    render(<AddonConfigStep />);

    expect(screen.getByText('No add-ons are currently queued for configuration.')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Choose Add-ons' }));
    expect(useWizardStore.getState().currentStep).toBe(6);

    fireEvent.click(screen.getByRole('button', { name: 'Continue to Finish' }));
    expect(useWizardStore.getState().currentStep).toBe(8);
  });

  it('submits Google Workspace config and advances through queue', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'google',
      mcp_servers: ['google'],
      callback_urls: ['https://oauth.example.com/google/callback'],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/42' },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        oauth_status_error: 'OAuth proxy unreachable',
        google_oauth_connected: true,
      },
      timezone: 'UTC',
      discordChannelId: '999888',
    });

    render(<AddonConfigStep />);

    const subNav = screen.getByRole('navigation', { name: 'Selected apps progress' });
    expect(subNav.querySelectorAll('button')).toHaveLength(2);
    expect(screen.getByRole('button', { name: 'Google (configured)' }).getAttribute('aria-current')).toBe('step');
    expect(screen.getByRole('button', { name: 'Bluesky' }).getAttribute('aria-current')).toBeNull();
    expect(screen.queryByText(/OAuth proxy unreachable/)).toBeNull();
    expect(screen.queryByLabelText('Timezone')).toBeNull();
    expect(screen.queryByLabelText('Discord Channel ID (optional)')).toBeNull();

    // Walkthrough disclosure sits directly after Client Secret and before Primary Email.
    const clientSecretInput = screen.getByLabelText('Google OAuth Client Secret');
    const googleHelp = screen.getByRole('button', {
      name: 'Need help getting a Google OAuth Client ID and Secret?',
    });
    const primaryEmailInput = screen.getByLabelText('Primary Email (optional)');
    expect(clientSecretInput.compareDocumentPosition(googleHelp) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(googleHelp.compareDocumentPosition(primaryEmailInput) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    fireEvent.click(googleHelp);

    // Direct links point to project creation, Gmail/Calendar APIs, and Google Auth Platform.
    expect(screen.getByRole('link', { name: 'Create a Google Cloud project' }).getAttribute('href')).toBe(
      'https://console.cloud.google.com/projectcreate',
    );
    expect(screen.getByRole('link', { name: 'Gmail API' }).getAttribute('href')).toBe(
      'https://console.cloud.google.com/apis/library/gmail.googleapis.com',
    );
    expect(screen.getByRole('link', { name: 'Google Calendar API' }).getAttribute('href')).toBe(
      'https://console.cloud.google.com/apis/library/calendar-json.googleapis.com',
    );
    expect(screen.getByRole('link', { name: 'Google Auth Platform' }).getAttribute('href')).toBe(
      'https://console.cloud.google.com/auth/overview',
    );
    expect(screen.getByRole('link', { name: 'Google Auth Platform Clients' }).getAttribute('href')).toBe(
      'https://console.cloud.google.com/auth/clients',
    );

    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-123' } });
    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-456' } });
    fireEvent.change(screen.getByLabelText('Primary Email (optional)'), { target: { value: 'alex@example.com' } });
    fireEvent.change(screen.getByLabelText('Assistant Email (optional)'), { target: { value: 'aerial@example.com' } });
    const gmailSwitch = screen.getByRole('switch', { name: 'Enable Gmail' });
    expect(gmailSwitch.getAttribute('aria-checked')).toBe('true');
    fireEvent.click(screen.getByText('Enable Gmail'));
    expect(gmailSwitch.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(screen.getByRole('switch', { name: 'Enable Calendar' }));
    expect(screen.queryByLabelText('Proactively monitor email & calendar')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Save & Continue' }));

    await waitFor(() => {
      expect(screen.getByText('Config saved')).toBeTruthy();
    });
    expect(screen.queryByText('Google Workspace configuration saved.')).toBeNull();

    expect(configureAddon).toHaveBeenCalledWith(
      'google',
      expect.objectContaining({
        client_id: 'cid-123',
        callback_base_url: window.location.origin,
        secrets: {
          GOOGLE_OAUTH_CLIENT_SECRET: 'csec-456',
        },
        primary_email: 'alex@example.com',
        assistant_email: 'aerial@example.com',
        channel_id: '999888',
        timezone: 'UTC',
        enable_gmail: false,
        enable_calendar: false,
      }),
    );

    expect(screen.queryByText(/OAuth Callback URLs:/)).toBeNull();
    expect(screen.getByRole('link', { name: 'https://github.com/acme/aerial-config/pull/42' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Save/ })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Next App' }));
    expect(screen.getByRole('button', { name: 'Google (configured)' }).getAttribute('data-completed')).toBe('true');
    expect(screen.getByRole('button', { name: 'Bluesky' }).getAttribute('aria-current')).toBe('step');
    expect(screen.getByRole('heading', { name: 'Connect Bluesky' })).toBeTruthy();

    // Clicking a connector pill in the sub-progress strip jumps directly back to it.
    fireEvent.click(screen.getByRole('button', { name: 'Google (configured)' }));
    expect(screen.getByRole('heading', { name: 'Connect Google Workspace' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Google (configured)' }).getAttribute('aria-current')).toBe('step');
  });

  it('manages multi-account Bluesky form and maps app password secrets', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'bluesky',
      mcp_servers: ['bsky-main'],
      callback_urls: [],
      require_approval_tools: [],
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      selectedAddons: ['bluesky'],
      discordChannelId: '555666',
    });

    render(<AddonConfigStep />);

    expect(screen.queryByLabelText('Notification Channel ID (optional)')).toBeNull();
    expect(
      screen.getByText(
        'Short internal name Aerial uses to tell accounts apart (lowercase letters, numbers, -, _).',
      ),
    ).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Account nickname'), { target: { value: 'bot' } });
    fireEvent.change(screen.getByLabelText('Handle'), { target: { value: 'aerial.bsky.social' } });
    fireEvent.change(screen.getByLabelText('App Password'), { target: { value: 'app-pass-1' } });
    fireEvent.click(screen.getByRole('switch', { name: 'Require approval before posting' }));
    fireEvent.click(screen.getByRole('switch', { name: 'Watch mentions' }));
    fireEvent.click(screen.getByRole('button', { name: '+ Add Bluesky Account' }));
    expect(screen.getByText('Bluesky Account 2')).toBeTruthy();
    const aliasInputs = screen.getAllByLabelText('Account nickname');
    fireEvent.change(aliasInputs[1]!, { target: { value: 'alt' } });
    const handleInputs = screen.getAllByLabelText('Handle');
    fireEvent.change(handleInputs[1]!, { target: { value: 'alt.bsky.social' } });
    const pwInputs = screen.getAllByLabelText('App Password');
    fireEvent.change(pwInputs[1]!, { target: { value: 'pw2' } });
    const approvalBoxes = screen.getAllByRole('switch', { name: 'Require approval before posting' });
    fireEvent.click(approvalBoxes[1]!);
    const watchBoxes = screen.getAllByRole('switch', { name: 'Watch mentions' });
    fireEvent.click(watchBoxes[1]!);

    const removeButtons = screen.getAllByRole('button', { name: 'Remove' });
    fireEvent.click(removeButtons[1]!);
    expect(screen.queryByText('Bluesky Account 2')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));
    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });

    expect(configureAddon).toHaveBeenCalledWith('bluesky', {
      accounts: [
        {
          alias: 'bot',
          handle: 'aerial.bsky.social',
          channel_id: '555666',
          require_approval_on_writes: false,
          watch_events: true,
        },
      ],
      secrets: {
        BSKY_BOT_APP_PASSWORD: 'app-pass-1',
      },
    });
  });

  it('submits X, Home Assistant, and Cloudflare forms and surfaces errors', async () => {
    const configureAddon = vi
      .fn()
      .mockResolvedValueOnce({
        addon: 'x',
        mcp_servers: ['x-main'],
        callback_urls: [],
        require_approval_tools: [],
      })
      .mockResolvedValueOnce({
        addon: 'homeassistant',
        mcp_servers: ['ha-mcp'],
        callback_urls: [],
        require_approval_tools: [],
      })
      .mockRejectedValueOnce(new Error('Invalid Cloudflare token'));

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      selectedAddons: ['x', 'homeassistant', 'cloudflare'],
    });

    render(<AddonConfigStep />);

    // X
    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-cid' } });
    fireEvent.change(screen.getByLabelText('X OAuth Client Secret'), { target: { value: 'x-sec' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), { target: { value: 'https://oauth.example.com' } });
    expect(
      screen.getByText(
        'Short internal name Aerial uses to tell accounts apart (lowercase letters, numbers, -, _).',
      ),
    ).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Account nickname'), { target: { value: 'primary' } });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Stay signed in' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Publish posts' }));
    fireEvent.click(screen.getByRole('button', { name: '+ Add X Account' }));
    expect(screen.getByText('X Account 2')).toBeTruthy();
    const xAliases = screen.getAllByLabelText('Account nickname');
    fireEvent.change(xAliases[1]!, { target: { value: 'alt' } });
    const xRemoveButtons = screen.getAllByRole('button', { name: 'Remove' });
    fireEvent.click(xRemoveButtons[1]!);
    expect(screen.queryByText('X Account 2')).toBeNull();
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });
    act(() => {
      useWizardStore.setState({
        status: {
          mode: 'day2',
          oauth_status: { providers: [{ provider: 'x', account: 'primary', connected: true }] },
        },
      });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Next App' }));
    expect(screen.getByRole('heading', { name: 'Connect Home Assistant' })).toBeTruthy();

    // Home Assistant
    fireEvent.change(screen.getByLabelText('Home Assistant Connection URL'), {
      target: { value: 'http://homeassistant.local:8086/mcp/secret-path' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Continue' }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Cloudflare' })).toBeTruthy();
    });
    expect(configureAddon).toHaveBeenNthCalledWith(2, 'homeassistant', {
      secrets: {
        HA_TOKEN: 'http://homeassistant.local:8086/mcp/secret-path',
      },
    });

    // Cloudflare error
    fireEvent.change(screen.getByLabelText('Cloudflare API Token'), { target: { value: 'bad-tok' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Invalid Cloudflare token');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().addonQueueIndex).toBe(1);
    expect(screen.getByRole('heading', { name: 'Connect Home Assistant' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().addonQueueIndex).toBe(0);
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(useWizardStore.getState().currentStep).toBe(6);
  });

  it('renders a single Back button on 2nd+ add-ons and persists savedAddons across remount', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'x',
      mcp_servers: ['x-main'],
      callback_urls: [],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      selectedAddons: ['x', 'cloudflare'],
      addonQueueIndex: 0,
      savedAddons: {},
    });

    const { unmount } = render(<AddonConfigStep />);
    expect(screen.queryByRole('button', { name: 'Previous app' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Choose Apps' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Back' })).toBeTruthy();

    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), {
      target: { value: 'https://oauth.example.com' },
    });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });
    act(() => {
      useWizardStore.setState({
        status: {
          mode: 'day2',
          oauth_status: { providers: [{ provider: 'x', account: 'main', connected: true }] },
        },
      });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Next App' }));
    expect(screen.getByRole('heading', { name: 'Connect Cloudflare' })).toBeTruthy();
    expect(JSON.parse(window.localStorage.getItem('aerial-setup-saved-addons') ?? '{}')).toEqual({
      x: true,
    });

    expect(screen.queryByRole('button', { name: 'Previous app' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Choose Apps' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Back' })).toBeTruthy();

    // Jump back to X via the top substep pill.
    fireEvent.click(screen.getByRole('button', { name: 'X (configured)' }));
    expect(screen.getByRole('heading', { name: 'Connect X (Twitter)' })).toBeTruthy();

    unmount();
    render(<AddonConfigStep />);
    expect(screen.getByRole('button', { name: 'X (configured)' })).toBeTruthy();
  });

  it('submits Google with empty optional fields, shows loading state, and advances to finish when no PR URL is returned', async () => {
    let resolveReq!: (v: {
      addon: string;
      mcp_servers: string[];
      callback_urls: string[];
      require_approval_tools: string[];
    }) => void;
    const configureAddon = vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveReq = resolve;
        }),
    );
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        google_oauth_connected: true,
      },
      selectedAddons: ['google'],
      timezone: '',
      discordChannelId: '',
    });
    render(<AddonConfigStep />);
    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Reconnect Google' }) as HTMLButtonElement).disabled).toBe(true);
    resolveReq({
      addon: 'google',
      mcp_servers: ['google'],
      callback_urls: [],
      require_approval_tools: [],
    });
    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });
  });

  it('auto-advances through minimal submissions for Bluesky, X, Home Assistant, and Cloudflare', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'ok',
      mcp_servers: [],
      callback_urls: [],
      require_approval_tools: [],
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: null,
      selectedAddons: ['bluesky', 'x', 'homeassistant', 'cloudflare'],
      discordChannelId: '',
    });
    render(<AddonConfigStep />);

    // Bluesky minimal (empty handle, channel, password)
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect X (Twitter)' })).toBeTruthy();
    });

    // X minimal (uncheck default scopes)
    fireEvent.click(screen.getByRole('checkbox', { name: 'Read posts & profile' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Stay signed in' }));
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Home Assistant' })).toBeTruthy();
    });

    // HA minimal
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Cloudflare' })).toBeTruthy();
    });

    // Cloudflare minimal (last in queue -> advances to step 8)
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });
  });

  it('rejects symbol-only and colliding Bluesky aliases before submitting', async () => {
    const configureAddon = vi.fn();
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2' },
      selectedAddons: ['bluesky'],
    });
    render(<AddonConfigStep />);

    // Symbol-only alias
    fireEvent.change(screen.getByLabelText('Account nickname'), { target: { value: '---' } });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    expect(screen.getByRole('alert').textContent).toContain('must include at least one letter or number');
    expect(configureAddon).not.toHaveBeenCalled();

    // Colliding aliases ('my-bot' and 'my_bot')
    fireEvent.change(screen.getByLabelText('Account nickname'), { target: { value: 'my-bot' } });
    fireEvent.click(screen.getByRole('button', { name: '+ Add Bluesky Account' }));
    const aliases = screen.getAllByLabelText('Account nickname');
    fireEvent.change(aliases[1]!, { target: { value: 'my_bot' } });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    expect(screen.getByRole('alert').textContent).toContain('normalize to the same nickname "MY_BOT"');
    expect(configureAddon).not.toHaveBeenCalled();
  });

  it('auto-lowercases mixed-case Bluesky and X aliases on input and submit', async () => {
    const configureAddon = vi
      .fn()
      .mockResolvedValueOnce({
        addon: 'bluesky',
        mcp_servers: ['bsky-aerialagent'],
        callback_urls: [],
        require_approval_tools: [],
      })
      .mockResolvedValueOnce({
        addon: 'x',
        mcp_servers: ['x-aerialx'],
        callback_urls: [],
        require_approval_tools: [],
      });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      selectedAddons: ['bluesky', 'x'],
    });
    render(<AddonConfigStep />);

    const bskyAlias = screen.getByLabelText('Account nickname') as HTMLInputElement;
    fireEvent.change(bskyAlias, { target: { value: 'AerialAgent' } });
    expect(bskyAlias.value).toBe('aerialagent');
    fireEvent.change(screen.getByLabelText('Handle'), { target: { value: 'aerial.bsky.social' } });
    fireEvent.change(screen.getByLabelText('App Password'), { target: { value: 'app-pass' } });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect X (Twitter)' })).toBeTruthy();
    });
    expect(configureAddon).toHaveBeenNthCalledWith(1, 'bluesky', {
      accounts: [
        {
          alias: 'aerialagent',
          handle: 'aerial.bsky.social',
          require_approval_on_writes: true,
          watch_events: false,
        },
      ],
      secrets: {
        BSKY_AERIALAGENT_APP_PASSWORD: 'app-pass',
      },
    });

    const xAlias = screen.getByLabelText('Account nickname') as HTMLInputElement;
    fireEvent.change(xAlias, { target: { value: 'AerialX' } });
    expect(xAlias.value).toBe('aerialx');
    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-cid' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), { target: { value: 'https://oauth.example.com' } });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);

    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });
    act(() => {
      useWizardStore.setState({
        status: {
          mode: 'day2',
          oauth_status: { providers: [{ provider: 'x', account: 'aerialx', connected: true }] },
        },
      });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Finish Setup' }));
    expect(useWizardStore.getState().currentStep).toBe(8);
    expect(configureAddon).toHaveBeenNthCalledWith(2, 'x', {
      client_id: 'x-cid',
      callback_base_url: 'https://oauth.example.com',
      accounts: [
        {
          alias: 'aerialx',
          scopes: ['tweet.read', 'users.read', 'offline.access'],
          watch_events: false,
        },
      ],
    });
  });

  it('displays write-only Configured badges for already-configured addon secrets', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: {
          GOOGLE_OAUTH_CLIENT_SECRET: true,
          X_OAUTH_CLIENT_SECRET: true,
          HA_TOKEN: true,
          CLOUDFLARE_MCP_TOKEN: true,
        },
      },
      selectedAddons: ['google', 'x', 'homeassistant', 'cloudflare'],
    });
    render(<AddonConfigStep />);

    expect(screen.getAllByText('Configured')).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect(screen.getAllByText('Configured')).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect(screen.getAllByText('Configured')).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect(screen.getAllByText('Configured')).toHaveLength(1);
  });

  it('renders custom add-your-own example prompt using assistantName and supports copying', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    useWizardStore.setState({
      assistantName: 'GundamBot',
      selectedAddons: ['custom', 'cloudflare'],
      currentStep: 7,
    });
    render(<AddonConfigStep />);

    expect(screen.getByRole('heading', { name: 'Add Your Own' })).toBeTruthy();
    expect(screen.getByText('Ask GundamBot to add it')).toBeTruthy();
    expect(screen.getByText('@GundamBot how do I give you access to Notion?')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Save/ })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Copy Prompt' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('@GundamBot'));

    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(screen.getByRole('heading', { name: 'Connect Cloudflare' })).toBeTruthy();

    // Also test clipboard failure fallback when custom is last in queue
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    cleanup();
    useWizardStore.setState({
      assistantName: 'Aerial',
      selectedAddons: ['custom'],
      currentStep: 7,
    });
    render(<AddonConfigStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Copy Prompt' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copy failed' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Finish Setup' }));
    expect(useWizardStore.getState().currentStep).toBe(8);
  });

  it('submits Twilio form with secrets and optional SMS allowlist without internal naming', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [],
      require_approval_tools: [],
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        configured_keys: {
          TWILIO_AUTH_TOKEN: true,
          GEMINI_HARNESS_API_KEY: true,
        },
      },
      selectedAddons: ['twilio'],
    });

    const { container } = render(<AddonConfigStep />);

    expect(screen.getByRole('heading', { name: 'Connect Twilio' })).toBeTruthy();
    expect(container.textContent?.toLowerCase()).not.toContain('prospera');
    expect(screen.getAllByText('Configured')).toHaveLength(2);
    expect(screen.getByText('Need help getting your Twilio credentials and webhook URL?')).toBeTruthy();
    expect(screen.getByText('Need help getting a Gemini API key?')).toBeTruthy();
    expect((screen.getByLabelText('Twilio Auth Token') as HTMLInputElement).required).toBe(false);
    expect((screen.getByLabelText('Gemini API Key') as HTMLInputElement).required).toBe(false);

    fireEvent.change(screen.getByLabelText('Twilio Account SID'), { target: { value: 'AC123456' } });
    fireEvent.change(screen.getByLabelText('Twilio Auth Token'), { target: { value: 'tw-auth-tok' } });
    fireEvent.change(screen.getByLabelText('Twilio Phone Number'), { target: { value: '+15551234567' } });
    fireEvent.change(screen.getByLabelText('Public Webhook Base URL'), {
      target: { value: 'https://voice.example.com' },
    });
    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'gem-key-123' } });
    fireEvent.change(screen.getByLabelText('SMS Reply Allowlist (optional)'), {
      target: { value: '+15559876543, +15551112222' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));

    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });

    expect(configureAddon).toHaveBeenCalledWith('twilio', {
      twilio_account_sid: 'AC123456',
      twilio_from_number: '+15551234567',
      public_webhook_base_url: 'https://voice.example.com',
      sms_reply_allowlist: ['+15559876543', '+15551112222'],
      secrets: {
        TWILIO_AUTH_TOKEN: 'tw-auth-tok',
        GEMINI_HARNESS_API_KEY: 'gem-key-123',
      },
    });
  });

  it('submits minimal Twilio form with empty fields and no configured badges', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [],
      require_approval_tools: [],
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['twilio'],
    });

    render(<AddonConfigStep />);
    expect(screen.queryByText('Configured')).toBeNull();
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });
    expect(configureAddon).toHaveBeenCalledWith('twilio', {});
  });

  it('auto-advances on clean Twilio save even when wired status and callback URLs are returned', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [
        'https://voice.example.com/api/webhooks/twilio/voice',
        'https://voice.example.com/api/webhooks/twilio/sms',
      ],
      require_approval_tools: [],
      twilio_webhooks_status: 'wired',
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['twilio'],
    });

    render(<AddonConfigStep />);
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    await waitFor(() => {
      expect(useWizardStore.getState().currentStep).toBe(8);
    });
  });

  it('stays on step with Retry Save and Finish Setup buttons when Twilio webhook auto-wiring fails', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [],
      require_approval_tools: [],
      twilio_webhooks_status: 'error',
      twilio_webhooks_error: 'phone number was not found on the Twilio account',
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['twilio'],
    });

    render(<AddonConfigStep />);
    fireEvent.change(screen.getByLabelText('Twilio Account SID'), { target: { value: 'AC123456' } });
    fireEvent.change(screen.getByLabelText('Twilio Auth Token'), { target: { value: 'tw-auth-tok' } });
    fireEvent.change(screen.getByLabelText('Twilio Phone Number'), { target: { value: '+15551234567' } });
    fireEvent.change(screen.getByLabelText('Public Webhook Base URL'), {
      target: { value: 'https://voice.example.com' },
    });
    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'gem-key-123' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));
    await waitFor(() => {
      expect(
        screen.getByText(
          'Twilio webhooks could not be wired automatically: phone number was not found on the Twilio account',
        ),
      ).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: 'Retry Save' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Finish Setup' })).toBeTruthy();

    configureAddon.mockResolvedValueOnce({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [],
      require_approval_tools: [],
      twilio_webhooks_status: 'error',
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry Save' }));
    await waitFor(() => {
      expect(screen.getByText('Twilio webhooks could not be wired automatically.')).toBeTruthy();
    });
  });

  it('renders pre-filled Cloudflare token template deep-link using assistantName', async () => {
    useWizardStore.setState({
      assistantName: 'GundamBot',
      selectedAddons: ['cloudflare'],
    });

    render(<AddonConfigStep />);

    fireEvent.click(
      screen.getByRole('button', { name: 'Need help getting a Cloudflare API Token?' }),
    );
    const inlineLink = screen.getByRole('link', { name: 'Create pre-filled Cloudflare Token' });
    const walkthroughLink = screen.getByRole('link', { name: 'Cloudflare API Tokens' });
    const href = inlineLink.getAttribute('href') ?? '';
    expect(href).toBe(walkthroughLink.getAttribute('href'));
    expect(inlineLink.getAttribute('target')).toBe('_blank');
    expect(inlineLink.getAttribute('rel')).toBe('noopener noreferrer');

    const parsed = new URL(href);
    expect(parsed.origin + parsed.pathname).toBe('https://dash.cloudflare.com/profile/api-tokens');
    expect(parsed.searchParams.get('accountId')).toBe('*');
    expect(parsed.searchParams.get('zoneId')).toBe('all');
    expect(parsed.searchParams.get('name')).toBe('GundamBot');
    expect(JSON.parse(parsed.searchParams.get('permissionGroupKeys') ?? '[]')).toEqual([
      { key: 'dns', type: 'edit' },
      { key: 'workers_scripts', type: 'edit' },
      { key: 'zone', type: 'read' },
    ]);

    useWizardStore.setState({ assistantName: '   ' });
    await waitFor(() => {
      const fallbackHref = screen
        .getByRole('link', { name: 'Create pre-filled Cloudflare Token' })
        .getAttribute('href')!;
      expect(new URL(fallbackHref).searchParams.get('name')).toBe('Aerial');
    });
  });

  it('renders Home Assistant MCP URL help disclosure with ha-mcp repository link', () => {
    useWizardStore.setState({
      selectedAddons: ['homeassistant'],
    });

    render(<AddonConfigStep />);

    expect(screen.queryByLabelText('Home Assistant URL')).toBeNull();
    expect(screen.getByLabelText('Home Assistant Connection URL')).toBeTruthy();
    fireEvent.click(
      screen.getByRole('button', { name: 'Need help getting your Home Assistant Connection URL?' }),
    );
    const haMcpLink = screen.getByRole('link', { name: 'Home Assistant Bridge Add-on' });
    expect(haMcpLink.getAttribute('href')).toBe('https://github.com/homeassistant-ai/ha-mcp');
    expect(haMcpLink.getAttribute('target')).toBe('_blank');
    expect(haMcpLink.getAttribute('rel')).toBe('noopener noreferrer');
  });

  it('renders single non-editable X callback URL, X redirect URI help, and hides Twilio webhook input when Funnel is active', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'x',
      mcp_servers: ['x'],
      callback_urls: [],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
      },
      selectedAddons: ['x', 'twilio'],
    });

    render(<AddonConfigStep />);

    // Without Funnel, editable X callback input is rendered and supports custom HTTPS URLs.
    const xInput = screen.getByLabelText('HTTPS Callback Base URL') as HTMLInputElement;
    expect(xInput.value).toBe('');

    fireEvent.change(xInput, { target: { value: 'not-a-valid-url' } });
    expect(screen.queryByRole('button', { name: /Copy/ })).toBeNull();

    fireEvent.change(xInput, { target: { value: 'http://insecure.example.com' } });
    expect(screen.queryByRole('button', { name: /Copy/ })).toBeNull();

    fireEvent.change(xInput, { target: { value: 'https://custom.example.com/' } });
    expect(screen.getByText('https://custom.example.com/oauth/x/callback')).toBeTruthy();
    expect(
      screen.getByText(
        'Must be registered under Callback URI / Redirect URL in the X Developer Portal before authorizing.',
      ),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole('button', { name: 'Need help getting an X OAuth Client ID and Secret?' }),
    );
    fireEvent.click(
      screen.getByRole('button', { name: 'Need help adding the X redirect URI?' }),
    );
    const portalLinks = screen.getAllByRole('link', { name: 'X Developer Portal' });
    expect(
      portalLinks.some(
        (link) =>
          link.getAttribute('href') === 'https://developer.x.com/en/portal/dashboard' &&
          link.getAttribute('target') === '_blank' &&
          link.getAttribute('rel') === 'noopener noreferrer',
      ),
    ).toBe(true);

    // When Funnel is active, X hides the editable input and uses Funnel for display, copy, and submit.
    useWizardStore.setState({
      status: {
        mode: 'day2',
        funnel_fqdn: 'aerial.tailnet.ts.net',
        oauth_status: { providers: [{ provider: 'x', account: 'main', connected: true }] },
      },
    });
    await waitFor(() => {
      expect(screen.queryByLabelText('HTTPS Callback Base URL')).toBeNull();
    });
    expect(screen.getByText('X OAuth Callback URL')).toBeTruthy();
    expect(screen.getByText('https://aerial.tailnet.ts.net/oauth/x/callback')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Copy Callback URL' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    expect(writeText).toHaveBeenCalledWith('https://aerial.tailnet.ts.net/oauth/x/callback');

    // Clipboard failure shows Copy failed feedback.
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Copied!' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copy failed' })).toBeTruthy();
    });

    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);
    await waitFor(() => {
      expect(configureAddon).toHaveBeenCalledWith(
        'x',
        expect.objectContaining({
          callback_base_url: 'https://aerial.tailnet.ts.net',
        }),
      );
    });

    // X stays on screen for authorization; clicking Next App advances to Twilio where Public Webhook Base URL input is hidden but still submitted.
    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Next App' }));
    expect(screen.getByRole('heading', { name: 'Connect Twilio' })).toBeTruthy();
    expect(screen.queryByLabelText('Public Webhook Base URL')).toBeNull();

    configureAddon.mockResolvedValueOnce({
      addon: 'twilio',
      mcp_servers: ['prospera'],
      callback_urls: [],
      require_approval_tools: [],
      twilio_webhooks_status: 'wired',
    });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
    await waitFor(() => {
      expect(configureAddon).toHaveBeenCalledWith(
        'twilio',
        expect.objectContaining({
          public_webhook_base_url: 'https://aerial.tailnet.ts.net',
        }),
      );
    });
  });

  it('persists queueIndex across remounts and optimistically updates configured_keys on save', async () => {
    const getStatus = vi.fn().mockResolvedValue({
      mode: 'day2',
      configured_keys: { CLOUDFLARE_MCP_TOKEN: true },
    });
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'cloudflare',
      mcp_servers: ['cloudflare'],
      callback_urls: [],
      require_approval_tools: [],
      pr: { url: 'https://github.com/acme/aerial-config/pull/55' },
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon, getStatus }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['google', 'cloudflare'],
      addonQueueIndex: 0,
    });

    const { unmount } = render(<AddonConfigStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect(useWizardStore.getState().addonQueueIndex).toBe(1);
    expect(window.localStorage.getItem('aerial-setup-addon-queue-index')).toBe('1');
    unmount();

    // Remounting restores the active add-on at index 1 (Cloudflare).
    render(<AddonConfigStep />);
    expect(screen.getByRole('heading', { name: 'Connect Cloudflare' })).toBeTruthy();

    fireEvent.change(screen.getByLabelText('Cloudflare API Token'), {
      target: { value: 'cf-token-123' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));

    await waitFor(() => {
      expect(useWizardStore.getState().status?.configured_keys?.['CLOUDFLARE_MCP_TOKEN']).toBe(true);
    });
    expect(screen.getByRole('link', { name: 'https://github.com/acme/aerial-config/pull/55' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Save/ })).toBeNull();
    expect(screen.getByRole('button', { name: 'Finish Setup' })).toBeTruthy();
    expect(getStatus).toHaveBeenCalledTimes(3);
  });

  it('displays Google OAuth redirect URI with Copy Redirect URI button in setup instructions', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    useWizardStore.setState({
      apiClient: makeMockClient(),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['google'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    fireEvent.click(
      screen.getByRole('button', { name: 'Need help getting a Google OAuth Client ID and Secret?' }),
    );
    const expectedRedirectUri = `${window.location.origin}/oauth2callback`;
    expect(screen.getByText(expectedRedirectUri)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Copy Redirect URI' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    expect(writeText).toHaveBeenCalledWith(expectedRedirectUri);

    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Copied!' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copy failed' })).toBeTruthy();
    });
  });

  it('uses Tailscale Funnel HTTPS origin for Google redirect URI and callback_base_url when Funnel is active', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'google',
      mcp_servers: ['google'],
      callback_urls: [],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        configured_keys: {},
        funnel_fqdn: 'aerial.tailnet.ts.net',
        google_oauth_connected: true,
      },
      selectedAddons: ['google'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    fireEvent.click(
      screen.getByRole('button', { name: 'Need help getting a Google OAuth Client ID and Secret?' }),
    );
    const expectedRedirectUri = 'https://aerial.tailnet.ts.net/oauth2callback';
    expect(screen.getByText(expectedRedirectUri)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Copy Redirect URI' }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(expectedRedirectUri);
    });

    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-funnel' } });
    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-funnel' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save & Finish' }));

    await waitFor(() => {
      expect(configureAddon).toHaveBeenCalledWith(
        'google',
        expect.objectContaining({
          client_id: 'cid-funnel',
          callback_base_url: 'https://aerial.tailnet.ts.net',
          secrets: { GOOGLE_OAUTH_CLIENT_SECRET: 'csec-funnel' },
        }),
      );
    });
  });

  it('renders Sign in with Google action when credentials are configured, supports email fallback, and handles success and error states', async () => {
    let resolveAuth!: (value: { auth_url: string; message?: string }) => void;
    const startGoogleAuth = vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveAuth = resolve;
        }),
    );
    const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null);

    useWizardStore.setState({
      apiClient: makeMockClient({ startGoogleAuth }),
      status: {
        mode: 'day2',
        configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
      },
      selectedAddons: ['google'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    expect(screen.getByText('Authorize Google Account')).toBeTruthy();
    const fallbackInput = screen.getByLabelText('Google Account Email');

    // Empty email disables Sign in with Google without calling API
    const signInButton = screen.getByRole('button', { name: 'Sign in with Google' }) as HTMLButtonElement;
    expect(signInButton.disabled).toBe(true);
    fireEvent.click(signInButton);
    expect(startGoogleAuth).not.toHaveBeenCalled();

    // Enter fallback email and start auth
    fireEvent.change(fallbackInput, { target: { value: 'fallback@example.com' } });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
    expect(screen.queryByRole('button', { name: 'Waiting for Google Workspace...' })).toBeNull();
    expect(screen.getByText('Starting the Google connector…')).toBeTruthy();
    expect(
      screen.getByText('Your sign-in button will unlock automatically in a few seconds.'),
    ).toBeTruthy();
    expect(startGoogleAuth).toHaveBeenCalledWith('fallback@example.com');

    resolveAuth({
      auth_url: 'https://accounts.google.com/o/oauth2/auth?state=xyz',
      message:
        '**ACTION REQUIRED: Authenticate with Google** Open https://accounts.google.com/o/oauth2/auth?state=xyz and **retry their original command**.',
    });

    await waitFor(() => {
      const signInLink = screen.getByRole('link', { name: 'Continue to Google Sign-In' });
      expect(signInLink.getAttribute('href')).toBe('https://accounts.google.com/o/oauth2/auth?state=xyz');
      expect(signInLink.getAttribute('target')).toBe('_blank');
      expect(signInLink.getAttribute('rel')).toBe('noopener noreferrer');
    });
    expect(screen.queryByRole('button', { name: 'Sign in with Google' })).toBeNull();
    expect(
      screen.getByText('Opens Google sign-in in a new tab. Come back here once authorized.'),
    ).toBeTruthy();
    expect(screen.queryByText(/ACTION REQUIRED/)).toBeNull();
    expect(screen.queryByText(/retry their original command/)).toBeNull();
    expect(openSpy).not.toHaveBeenCalled();

    // Primary email takes precedence and error feedback renders when google-mcp is not ready
    startGoogleAuth.mockRejectedValueOnce(new Error('google-mcp is still starting up'));
    fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
      target: { value: 'primary@example.com' },
    });
    expect(screen.queryByLabelText('Google Account Email')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('google-mcp is still starting up');
    });
    expect(startGoogleAuth).toHaveBeenLastCalledWith('primary@example.com');

    openSpy.mockRestore();
  });

  it('renders per-account Authorize links and Connected badge after saving X credentials', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'x',
      mcp_servers: ['x-main', 'x-bot'],
      callback_urls: ['https://oauth.example.com/oauth/x/callback'],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        oauth_status: {
          providers: [
            { provider: 'x', account: 'main', auth_type: 'oauth2', connected: true },
            { provider: 'x', account: 'bot', auth_type: 'oauth2', connected: false },
          ],
        },
      },
      selectedAddons: ['x'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-client-1' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), {
      target: { value: 'https://oauth.example.com/' },
    });
    fireEvent.click(screen.getByRole('button', { name: '+ Add X Account' }));
    const aliasInputs = screen.getAllByLabelText('Account nickname');
    fireEvent.change(aliasInputs[1]!, { target: { value: 'bot' } });

    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);

    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });
    expect(screen.getByText('Config saved')).toBeTruthy();
    expect(screen.queryByText('X configuration saved.')).toBeNull();

    const mainLink = screen.getByRole('link', { name: 'Authorize @main on X' });
    expect(mainLink.getAttribute('href')).toBe('https://oauth.example.com/oauth/x/main/start?popup=1');
    expect(mainLink.getAttribute('target')).toBe('_blank');
    expect(mainLink.getAttribute('rel')).toBe('noopener noreferrer');
    expect(mainLink.getAttribute('data-variant')).toBe('primary');

    const botLink = screen.getByRole('link', { name: 'Authorize @bot on X' });
    expect(botLink.getAttribute('href')).toBe('https://oauth.example.com/oauth/x/bot/start?popup=1');
    expect(botLink.getAttribute('target')).toBe('_blank');
    expect(botLink.getAttribute('rel')).toBe('noopener noreferrer');
    expect(botLink.getAttribute('data-variant')).toBe('primary');

    expect(screen.getAllByText('Connected')).toHaveLength(1);
    expect(screen.queryByText(/OAuth Callback URLs:/)).toBeNull();
  });

  it('gates X authorize link until registered, polls refreshStatus, and unlocks Connected badge', async () => {
    vi.useFakeTimers();
    try {
      const configureAddon = vi.fn().mockResolvedValue({
        addon: 'x',
        mcp_servers: ['x-aerial'],
        callback_urls: ['https://oauth.example.com/oauth/x/callback'],
        require_approval_tools: [],
      });
      const refreshStatus = vi.fn().mockResolvedValue(undefined);

      useWizardStore.setState({
        apiClient: makeMockClient({ configureAddon }),
        refreshStatus,
        status: {
          mode: 'day2',
          oauth_status: {
            providers: [],
          },
        },
        selectedAddons: ['x'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('X OAuth Client ID'), {
        target: { value: 'x-client-1' },
      });
      fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), {
        target: { value: 'https://oauth.example.com' },
      });
      fireEvent.change(screen.getByLabelText('Account nickname'), {
        target: { value: 'aerial' },
      });

      await act(async () => {
        fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);
      });

      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
      expect(screen.getByText('Config saved')).toBeTruthy();
      expect(screen.queryByRole('link', { name: 'Authorize @aerial on X' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Waiting for @aerial...' })).toBeNull();
      expect(screen.getByText('Syncing the X connector…')).toBeTruthy();
      expect(
        screen.getByText('Your authorize button will unlock automatically in a few seconds.'),
      ).toBeTruthy();
      expect(screen.getByText('Waiting for the X connector to finish syncing…')).toBeTruthy();

      refreshStatus.mockClear();
      await act(async () => {
        vi.advanceTimersByTime(2500);
      });
      expect(refreshStatus).toHaveBeenCalledTimes(1);

      // Registration lands in oauth_status: link unlocks, loading row disappears.
      await act(async () => {
        useWizardStore.setState({
          status: {
            mode: 'day2',
            oauth_status: {
              providers: [
                { provider: 'x', account: 'aerial', auth_type: 'oauth2', connected: false },
              ],
            },
          },
        });
      });

      const aerialLink = screen.getByRole('link', { name: 'Authorize @aerial on X' });
      expect(aerialLink.getAttribute('href')).toBe('https://oauth.example.com/oauth/x/aerial/start?popup=1');
      expect(screen.queryByText('Syncing the X connector…')).toBeNull();
      expect(screen.queryByText('Waiting for the X connector to finish syncing…')).toBeNull();
      expect(screen.queryByText('Connected')).toBeNull();

      // Returning to the window triggers a refresh while still unconnected.
      refreshStatus.mockClear();
      await act(async () => {
        window.dispatchEvent(new Event('focus'));
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(refreshStatus).toHaveBeenCalledTimes(2);

      // Once connected, Connected badge appears.
      await act(async () => {
        useWizardStore.setState({
          status: {
            mode: 'day2',
            oauth_status: {
              providers: [
                { provider: 'x', account: 'aerial', auth_type: 'oauth2', connected: true },
              ],
            },
          },
        });
      });

      expect(screen.getByText('Connected')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('parses egress-proxy array and legacy map shapes in X OAuth status helpers', () => {
    expect(isXOAuthAccountRegistered(null, 'main')).toBe(false);
    expect(isXOAuthAccountRegistered({ providers: [] }, '')).toBe(false);
    expect(
      isXOAuthAccountRegistered(
        { providers: [{ provider: 'x', account: '', connected: false }] },
        'main',
      ),
    ).toBe(true);
    expect(
      isXOAuthAccountRegistered(
        {
          providers: [
            { provider: 'x', account: '', connected: false },
            { provider: 'x', account: 'bot', connected: false },
          ],
        },
        'main',
      ),
    ).toBe(false);
    expect(
      isXOAuthAccountConnected(
        { providers: [{ provider: 'X', account: 'Aerial', connected: true }] },
        'aerial',
      ),
    ).toBe(true);
    expect(
      isXOAuthAccountConnected(
        { providers: { x: { accounts: { Main: { configured: true } } } } },
        'main',
      ),
    ).toBe(true);
    expect(
      isXOAuthAccountRegistered(
        { providers: { x: { accounts: { main: { connected: false } } } } },
        'other',
      ),
    ).toBe(false);
    expect(isXOAuthAccountConnected({ x: { connected: true } }, 'main')).toBe(true);
    expect(isXOAuthAccountRegistered({ providers: {} }, 'main')).toBe(false);
  });

  it('hides oauth_status_error on X until credentials are configured or saved', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'x',
      mcp_servers: ['x-main'],
      callback_urls: ['https://oauth.example.com/oauth/x/callback'],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        oauth_status_error: 'OAuth proxy unreachable',
        configured_keys: {},
      },
      selectedAddons: ['x'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    // Hidden before X credentials are configured or saved.
    expect(screen.queryByText(/OAuth proxy unreachable/)).toBeNull();

    // Shown after saving X credentials.
    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-client-1' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), {
      target: { value: 'https://oauth.example.com' },
    });
    fireEvent.submit(screen.getByRole('button', { name: 'Save & Finish' }).closest('form')!);

    await waitFor(() => {
      expect(screen.getByText(/OAuth proxy unreachable/)).toBeTruthy();
    });

    // Also shown immediately when X_OAUTH_CLIENT_SECRET is already configured.
    cleanup();
    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        oauth_status_error: 'OAuth proxy unreachable',
        configured_keys: { X_OAUTH_CLIENT_SECRET: true },
      },
      selectedAddons: ['x'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);
    expect(screen.getByText(/OAuth proxy unreachable/)).toBeTruthy();
  });

  it('reveals Authorize Google Account immediately on filled credentials and advances on Save & Continue', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'google',
      mcp_servers: ['google'],
      callback_urls: [],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: {
        mode: 'day2',
        oauth_status_error: 'OAuth proxy unreachable',
        configured_keys: {},
      },
      selectedAddons: ['google', 'bluesky'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    expect(screen.queryByText(/OAuth proxy unreachable/)).toBeNull();
    expect(screen.queryByText('Authorize Google Account')).toBeNull();

    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-999' } });
    expect(screen.queryByText('Authorize Google Account')).toBeNull();

    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-999' } });
    expect(screen.getByText('Authorize Google Account')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Sign in with Google' })).toBeTruthy();

    fireEvent.submit(screen.getByRole('button', { name: 'Save & Continue' }).closest('form')!);

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Connect Bluesky' })).toBeTruthy();
    });
    expect(useWizardStore.getState().addonQueueIndex).toBe(1);
    expect(screen.queryByText(/OAuth proxy unreachable/)).toBeNull();
  });

  it('auto-saves unsaved Google credentials on Sign in with Google and surfaces save errors without calling startGoogleAuth', async () => {
    const configureAddon = vi
      .fn()
      .mockRejectedValueOnce(new Error('Infisical write failed'))
      .mockRejectedValueOnce('unexpected failure')
      .mockResolvedValueOnce({
        addon: 'google',
        mcp_servers: ['google'],
        callback_urls: [],
        require_approval_tools: [],
      });
    const startGoogleAuth = vi.fn().mockResolvedValue({
      auth_url: 'https://accounts.google.com/o/oauth2/auth?state=autosaved',
    });
    const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null);

    try {
      useWizardStore.setState({
        apiClient: makeMockClient({ configureAddon, startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: {},
        },
        selectedAddons: ['google'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-auto' } });
      fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-auto' } });
      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      // Save failure surfaces in googleAuthState without calling startGoogleAuth.
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Infisical write failed');
      });
      expect(configureAddon).toHaveBeenCalledTimes(1);
      expect(startGoogleAuth).not.toHaveBeenCalled();

      // Non-Error save failure uses fallback message without calling startGoogleAuth.
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to save Google Workspace configuration.');
      });
      expect(configureAddon).toHaveBeenCalledTimes(2);
      expect(startGoogleAuth).not.toHaveBeenCalled();

      // Retry succeeds: saves first, then starts Google OAuth.
      fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
      await waitFor(() => {
        expect(screen.getByRole('link', { name: 'Continue to Google Sign-In' }).getAttribute('href')).toBe(
          'https://accounts.google.com/o/oauth2/auth?state=autosaved',
        );
      });
      expect(configureAddon).toHaveBeenCalledTimes(3);
      expect(configureAddon).toHaveBeenLastCalledWith(
        'google',
        expect.objectContaining({
          client_id: 'cid-auto',
          secrets: { GOOGLE_OAUTH_CLIENT_SECRET: 'csec-auto' },
          primary_email: 'alex@example.com',
        }),
      );
      expect(startGoogleAuth).toHaveBeenCalledWith('alex@example.com');
      expect(screen.getByText('Config saved')).toBeTruthy();
      expect(screen.queryByText('Google Workspace configuration saved.')).toBeNull();
      expect(openSpy).not.toHaveBeenCalled();
    } finally {
      openSpy.mockRestore();
    }
  });

  it('ignores auto-save completion if unmounted before save finishes', async () => {
    let resolveSave!: (v: {
      addon: string;
      mcp_servers: string[];
      callback_urls: string[];
      require_approval_tools: string[];
    }) => void;
    const configureAddon = vi.fn().mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSave = resolve;
        }),
    );
    const startGoogleAuth = vi.fn();

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon, startGoogleAuth }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['google'],
      addonQueueIndex: 0,
    });

    const { unmount } = render(<AddonConfigStep />);
    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-u' } });
    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-u' } });
    fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
      target: { value: 'alex@example.com' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
    unmount();

    await act(async () => {
      resolveSave({
        addon: 'google',
        mcp_servers: ['google'],
        callback_urls: [],
        require_approval_tools: [],
      });
      await Promise.resolve();
    });
    expect(startGoogleAuth).not.toHaveBeenCalled();
  });

  it('auto-retries Google sign-in on 503 with friendly waiting state until ready', async () => {
    vi.useFakeTimers();
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(null);
    try {
      const startGoogleAuth = vi
        .fn()
        .mockRejectedValueOnce(new ApiError(503, 'Starting the Google connector…'))
        .mockResolvedValueOnce({
          auth_url: 'https://accounts.google.com/o/oauth2/auth?state=ready',
          message: 'Open the link to finish sign-in.',
        });

      useWizardStore.setState({
        apiClient: makeMockClient({ startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        },
        selectedAddons: ['google', 'bluesky'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), {
        target: { value: 'cid-ready' },
      });
      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
        await Promise.resolve();
      });

      expect(startGoogleAuth).toHaveBeenCalledTimes(1);
      expect(screen.getByText('Starting the Google connector…')).toBeTruthy();
      expect(
        screen.getByText('Your sign-in button will unlock automatically in a few seconds.'),
      ).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Waiting for Google Workspace...' })).toBeNull();
      expect(screen.getByText('Waiting for the Google connector to finish starting…')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3_000);
      });

      expect(startGoogleAuth).toHaveBeenCalledTimes(2);
      expect(screen.getByRole('link', { name: 'Continue to Google Sign-In' }).getAttribute('href')).toBe(
        'https://accounts.google.com/o/oauth2/auth?state=ready',
      );
      expect(
        screen.getByText('Opens Google sign-in in a new tab. Come back here once authorized.'),
      ).toBeTruthy();
      expect(screen.queryByText('Waiting for the Google connector to finish starting…')).toBeNull();
      expect(screen.queryByText('Open the link to finish sign-in.')).toBeNull();
      expect(openSpy).not.toHaveBeenCalled();
    } finally {
      openSpy.mockRestore();
      vi.useRealTimers();
    }
  });

  it('updates waiting banner dynamically with pod phase messages and falls back when 503 message is empty', async () => {
    vi.useFakeTimers();
    try {
      const startGoogleAuth = vi
        .fn()
        .mockRejectedValueOnce(new ApiError(503, 'Downloading the Google connector…'))
        .mockRejectedValueOnce(new ApiError(503, 'Almost ready…'))
        .mockRejectedValueOnce(new ApiError(503, '   '))
        .mockResolvedValueOnce({
          auth_url: 'https://accounts.google.com/o/oauth2/auth?state=dynamic',
          message: 'Ready',
        });

      useWizardStore.setState({
        apiClient: makeMockClient({ startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        },
        selectedAddons: ['google'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
        await Promise.resolve();
      });
      expect(screen.getByText('Downloading the Google connector…')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3_000);
      });
      expect(screen.getByText('Almost ready…')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3_000);
      });
      expect(screen.getByText('Starting the Google connector…')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3_000);
      });
      expect(screen.getByRole('link', { name: 'Continue to Google Sign-In' }).getAttribute('href')).toBe(
        'https://accounts.google.com/o/oauth2/auth?state=dynamic',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('transitions to timeout error after 90 seconds of 503 responses', async () => {
    vi.useFakeTimers();
    try {
      const startGoogleAuth = vi
        .fn()
        .mockRejectedValue(new ApiError(503, 'Google Workspace service is still starting up. Retrying automatically...'));

      useWizardStore.setState({
        apiClient: makeMockClient({ startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        },
        selectedAddons: ['google'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
        await Promise.resolve();
      });

      expect(
        screen.getByText('Google Workspace service is still starting up. Retrying automatically...'),
      ).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(90_000);
      });

      expect(screen.getByRole('alert').textContent).toContain(
        'Google Workspace is still starting up. Wait a moment and click Sign in with Google again.',
      );
      const callsAtTimeout = startGoogleAuth.mock.calls.length;

      // No further retries after timeout.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      expect(startGoogleAuth).toHaveBeenCalledTimes(callsAtTimeout);
    } finally {
      vi.useRealTimers();
    }
  });

  it('surfaces non-503 Google auth errors immediately without retrying', async () => {
    vi.useFakeTimers();
    try {
      const startGoogleAuth = vi
        .fn()
        .mockRejectedValue(new ApiError(502, 'google-mcp rpc error: oauth credentials missing'));

      useWizardStore.setState({
        apiClient: makeMockClient({ startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        },
        selectedAddons: ['google'],
        addonQueueIndex: 0,
      });

      render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
        await Promise.resolve();
      });

      expect(screen.getByRole('alert').textContent).toContain('google-mcp rpc error: oauth credentials missing');
      expect(startGoogleAuth).toHaveBeenCalledTimes(1);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      expect(startGoogleAuth).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('cancels pending Google auth retry timer on unmount', async () => {
    vi.useFakeTimers();
    try {
      const startGoogleAuth = vi
        .fn()
        .mockRejectedValue(new ApiError(503, 'Google Workspace service is still starting up. Retrying automatically...'));

      useWizardStore.setState({
        apiClient: makeMockClient({ startGoogleAuth }),
        status: {
          mode: 'day2',
          configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
        },
        selectedAddons: ['google', 'bluesky'],
        addonQueueIndex: 0,
      });

      const { unmount } = render(<AddonConfigStep />);

      fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
        target: { value: 'alex@example.com' },
      });

      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));
        await Promise.resolve();
      });

      expect(startGoogleAuth).toHaveBeenCalledTimes(1);
      unmount();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      expect(startGoogleAuth).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('refreshes status on focus/visibilitychange, transitions from ready to connected Google state, and supports Reconnect Google', async () => {
    const startGoogleAuth = vi.fn().mockResolvedValue({
      auth_url: 'https://accounts.google.com/o/oauth2/auth?state=ready',
      message: 'Open the link to finish sign-in.',
    });
    const refreshStatus = vi
      .fn()
      // Mount refresh
      .mockImplementationOnce(async () => {})
      .mockImplementationOnce(async () => {})
      .mockImplementationOnce(async () => {})
      .mockImplementationOnce(async () => {
        useWizardStore.setState({
          status: {
            mode: 'day2',
            configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
            google_oauth_connected: true,
          },
        });
      });

    useWizardStore.setState({
      apiClient: makeMockClient({ startGoogleAuth }),
      refreshStatus,
      status: {
        mode: 'day2',
        configured_keys: { GOOGLE_OAUTH_CLIENT_SECRET: true },
      },
      selectedAddons: ['google'],
      addonQueueIndex: 0,
    });

    const { unmount } = render(<AddonConfigStep />);

    fireEvent.change(screen.getByLabelText('Primary Email (optional)'), {
      target: { value: 'alex@example.com' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Sign in with Google' }));

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Continue to Google Sign-In' })).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: 'Sign in with Google' })).toBeNull();
    expect(
      screen.getByText('Opens Google sign-in in a new tab. Come back here once authorized.'),
    ).toBeTruthy();

    // Auto-save on dirty email called refreshStatus once; reset before testing focus/visibilitychange.
    refreshStatus.mockClear();

    // Window focus refreshes status while awaiting OAuth.
    await act(async () => {
      fireEvent(window, new Event('focus'));
      await Promise.resolve();
    });
    expect(refreshStatus).toHaveBeenCalledTimes(1);

    // Hidden visibilitychange should not trigger refreshStatus.
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    fireEvent(document, new Event('visibilitychange'));
    expect(refreshStatus).toHaveBeenCalledTimes(1);

    // Visible visibilitychange triggers refreshStatus and flips to connected state.
    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
    await act(async () => {
      fireEvent(document, new Event('visibilitychange'));
      await Promise.resolve();
    });
    expect(refreshStatus).toHaveBeenCalledTimes(2);

    await waitFor(() => {
      expect(screen.getByText('Connected')).toBeTruthy();
      expect(screen.getByText('Google account connected.')).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Reconnect Google' })).toBeTruthy();
    });

    expect(screen.queryByRole('link', { name: 'Continue to Google Sign-In' })).toBeNull();
    expect(
      screen.queryByText('Opens Google sign-in in a new tab. Come back here once authorized.'),
    ).toBeNull();

    // Once connected, focus events no longer poll refreshStatus.
    fireEvent(window, new Event('focus'));
    expect(refreshStatus).toHaveBeenCalledTimes(2);

    // Clicking Reconnect Google keeps the sign-in link visible while connected.
    fireEvent.click(screen.getByRole('button', { name: 'Reconnect Google' }));
    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Continue to Google Sign-In' })).toBeTruthy();
    });
    expect(screen.getByText('Connected')).toBeTruthy();

    unmount();
  });

  it('persists non-secret Bluesky, Google, X, and Twilio drafts across unmount/remount without storing secrets', () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['bluesky', 'google', 'x', 'twilio'],
      addonQueueIndex: 0,
      savedAddons: {},
      addonDrafts: {},
    });

    const first = render(<AddonConfigStep />);

    // Bluesky: edit account 1 and add account 2, including secret app password.
    fireEvent.change(screen.getByLabelText('Account nickname'), { target: { value: 'personal' } });
    fireEvent.change(screen.getByLabelText('Handle'), { target: { value: 'alex.bsky.social' } });
    fireEvent.change(screen.getByLabelText('App Password'), { target: { value: 'bsky-super-secret' } });
    fireEvent.click(screen.getByRole('button', { name: '+ Add Bluesky Account' }));
    const nicknames = screen.getAllByLabelText('Account nickname');
    fireEvent.change(nicknames[1]!, { target: { value: 'bot' } });

    // Google
    fireEvent.click(screen.getByRole('button', { name: 'Google' }));
    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'g-client-id' } });
    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'g-super-secret' } });
    fireEvent.change(screen.getByLabelText('Primary Email (optional)'), { target: { value: 'owner@example.com' } });

    // X
    fireEvent.click(screen.getByRole('button', { name: 'X' }));
    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-client-id' } });
    fireEvent.change(screen.getByLabelText('X OAuth Client Secret'), { target: { value: 'x-super-secret' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), { target: { value: 'https://x.example.com' } });

    // Twilio
    fireEvent.click(screen.getByRole('button', { name: 'Twilio' }));
    fireEvent.change(screen.getByLabelText('Twilio Account SID'), { target: { value: 'AC999' } });
    fireEvent.change(screen.getByLabelText('Twilio Auth Token'), { target: { value: 'twilio-super-secret' } });
    fireEvent.change(screen.getByLabelText('Twilio Phone Number'), { target: { value: '+15550001111' } });
    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'gemini-super-secret' } });

    // Secrets must NEVER appear in localStorage or store addonDrafts.
    const rawStorage = window.localStorage.getItem('aerial-setup-addon-drafts') ?? '';
    expect(rawStorage).not.toContain('bsky-super-secret');
    expect(rawStorage).not.toContain('g-super-secret');
    expect(rawStorage).not.toContain('x-super-secret');
    expect(rawStorage).not.toContain('twilio-super-secret');
    expect(rawStorage).not.toContain('gemini-super-secret');
    const serializedStoreDrafts = JSON.stringify(useWizardStore.getState().addonDrafts);
    expect(serializedStoreDrafts).not.toContain('bsky-super-secret');
    expect(serializedStoreDrafts).not.toContain('g-super-secret');
    expect(serializedStoreDrafts).not.toContain('x-super-secret');
    expect(serializedStoreDrafts).not.toContain('twilio-super-secret');
    expect(serializedStoreDrafts).not.toContain('gemini-super-secret');

    first.unmount();

    // Remount and verify non-secret fields survived and secret fields are empty.
    useWizardStore.setState({ addonQueueIndex: 0 });
    render(<AddonConfigStep />);

    expect((screen.getAllByLabelText('Account nickname')[0] as HTMLInputElement).value).toBe('personal');
    expect((screen.getAllByLabelText('Handle')[0] as HTMLInputElement).value).toBe('alex.bsky.social');
    expect((screen.getAllByLabelText('App Password')[0] as HTMLInputElement).value).toBe('');
    expect((screen.getAllByLabelText('Account nickname')[1] as HTMLInputElement).value).toBe('bot');

    // Adding a third Bluesky account after remount assigns a unique id > existing ids.
    fireEvent.click(screen.getByRole('button', { name: '+ Add Bluesky Account' }));
    const bskyDraftIds = (useWizardStore.getState().addonDrafts.bluesky?.accounts ?? []).map((a) => a.id);
    expect(new Set(bskyDraftIds).size).toBe(3);

    fireEvent.click(screen.getByRole('button', { name: 'Google' }));
    expect((screen.getByLabelText('Google OAuth Client ID') as HTMLInputElement).value).toBe('g-client-id');
    expect((screen.getByLabelText('Google OAuth Client Secret') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('Primary Email (optional)') as HTMLInputElement).value).toBe('owner@example.com');

    fireEvent.click(screen.getByRole('button', { name: 'X' }));
    expect((screen.getByLabelText('X OAuth Client ID') as HTMLInputElement).value).toBe('x-client-id');
    expect((screen.getByLabelText('X OAuth Client Secret') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('HTTPS Callback Base URL') as HTMLInputElement).value).toBe('https://x.example.com');

    fireEvent.click(screen.getByRole('button', { name: 'Twilio' }));
    expect((screen.getByLabelText('Twilio Account SID') as HTMLInputElement).value).toBe('AC999');
    expect((screen.getByLabelText('Twilio Auth Token') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('Twilio Phone Number') as HTMLInputElement).value).toBe('+15550001111');
    expect((screen.getByLabelText('Gemini API Key') as HTMLInputElement).value).toBe('');
  });

  it('renders Configured badge on Bluesky App Password when BSKY_<ALIAS>_APP_PASSWORD is present', () => {
    useWizardStore.setState({
      status: {
        mode: 'day2',
        configured_keys: {
          BSKY_PERSONAL_APP_PASSWORD: true,
        },
      },
      selectedAddons: ['bluesky'],
      addonQueueIndex: 0,
      addonDrafts: {
        bluesky: {
          accounts: [
            { id: 1, alias: 'personal', handle: 'alex.bsky.social', requireApproval: true, watchEvents: false },
            { id: 2, alias: 'bot', handle: 'bot.bsky.social', requireApproval: true, watchEvents: false },
          ],
        },
      },
    });

    render(<AddonConfigStep />);

    const badges = screen.getAllByText('Configured');
    expect(badges).toHaveLength(1);
    const firstField = screen.getByLabelText('App Password', { selector: '#bsky-pw-1' }) as HTMLInputElement;
    const secondField = screen.getByLabelText('App Password', { selector: '#bsky-pw-2' }) as HTMLInputElement;
    expect(firstField.labels?.[0]?.parentElement?.textContent).toContain('Configured');
    expect(secondField.labels?.[0]?.parentElement?.textContent).not.toContain('Configured');
  });

  it('gates Google progression until credentials and OAuth sign-in are complete while keeping Skip App available', () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: {}, google_oauth_connected: false },
      selectedAddons: ['google', 'cloudflare'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    const saveBtn = screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement;
    const skipBtn = screen.getByRole('button', { name: 'Skip App' }) as HTMLButtonElement;
    expect(saveBtn.disabled).toBe(true);
    expect(skipBtn.disabled).toBe(false);
    expect(screen.getByRole('status').textContent).toContain('Enter your Google OAuth Client ID and Client Secret');

    fireEvent.change(screen.getByLabelText('Google OAuth Client ID'), { target: { value: 'cid-123' } });
    fireEvent.change(screen.getByLabelText('Google OAuth Client Secret'), { target: { value: 'csec-456' } });

    expect(saveBtn.disabled).toBe(true);
    expect(screen.getByRole('status').textContent).toBe(
      'Sign in with Google above to continue, or click Skip App.',
    );

    // Sign in with Google is disabled until an email is entered
    const signInBtn = screen.getByRole('button', { name: 'Sign in with Google' }) as HTMLButtonElement;
    expect(signInBtn.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('Google Account Email'), { target: { value: 'alex@example.com' } });
    expect(signInBtn.disabled).toBe(false);

    // Once Google OAuth is connected, Save & Continue unlocks and hint clears
    act(() => {
      useWizardStore.setState({
        status: { mode: 'day2', configured_keys: {}, google_oauth_connected: true },
      });
    });
    expect(saveBtn.disabled).toBe(false);
    expect(screen.queryByText('Sign in with Google above to continue, or click Skip App.')).toBeNull();
  });

  it('gates Bluesky, Home Assistant, Cloudflare, and Twilio progression until required fields or configured_keys are satisfied', () => {
    useWizardStore.setState({
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['bluesky', 'homeassistant', 'cloudflare', 'twilio'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    // Bluesky: disabled until handle + app password (or configured_keys) are present
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole('status').textContent).toContain('Bluesky');
    fireEvent.change(screen.getByLabelText('Handle'), { target: { value: 'aerial.bsky.social' } });
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(true);
    act(() => {
      useWizardStore.setState({
        status: { mode: 'day2', configured_keys: { BSKY_MAIN_APP_PASSWORD: true } },
      });
    });
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.queryByRole('status')).toBeNull();

    // Home Assistant: disabled until HA token or configured_keys.HA_TOKEN
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole('status').textContent).toContain('Home Assistant');
    fireEvent.change(screen.getByLabelText('Home Assistant Connection URL'), {
      target: { value: 'http://ha.local:8086/mcp' },
    });
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(false);

    // Cloudflare: disabled until CF token or configured_keys.CLOUDFLARE_MCP_TOKEN
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole('status').textContent).toContain('Cloudflare');
    act(() => {
      useWizardStore.setState({
        status: { mode: 'day2', configured_keys: { CLOUDFLARE_MCP_TOKEN: true } },
      });
    });
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(false);

    // Twilio: disabled until all required fields (or configured_keys) are satisfied
    fireEvent.click(screen.getByRole('button', { name: 'Skip App' }));
    expect((screen.getByRole('button', { name: 'Save & Finish' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole('status').textContent).toContain('Twilio');
    fireEvent.change(screen.getByLabelText('Twilio Account SID'), { target: { value: 'AC123' } });
    fireEvent.change(screen.getByLabelText('Twilio Auth Token'), { target: { value: 'tok-1' } });
    fireEvent.change(screen.getByLabelText('Twilio Phone Number'), { target: { value: '+15551234567' } });
    fireEvent.change(screen.getByLabelText('Public Webhook Base URL'), {
      target: { value: 'https://voice.example.com' },
    });
    expect((screen.getByRole('button', { name: 'Save & Finish' }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('Gemini API Key'), { target: { value: 'gem-1' } });
    expect((screen.getByRole('button', { name: 'Save & Finish' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('gates X Next App button after save until all X accounts are connected while keeping Skip App available', async () => {
    const configureAddon = vi.fn().mockResolvedValue({
      addon: 'x',
      mcp_servers: ['x-main'],
      callback_urls: [],
      require_approval_tools: [],
    });

    useWizardStore.setState({
      apiClient: makeMockClient({ configureAddon }),
      status: { mode: 'day2', configured_keys: {} },
      selectedAddons: ['x', 'cloudflare'],
      addonQueueIndex: 0,
    });

    render(<AddonConfigStep />);

    // Before save: Save & Continue disabled until required fields are filled
    expect((screen.getByLabelText('X OAuth Client Secret') as HTMLInputElement).required).toBe(true);
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('X OAuth Client ID'), { target: { value: 'x-cid' } });
    fireEvent.change(screen.getByLabelText('X OAuth Client Secret'), { target: { value: 'x-sec' } });
    fireEvent.change(screen.getByLabelText('HTTPS Callback Base URL'), {
      target: { value: 'https://oauth.example.com' },
    });
    expect((screen.getByRole('button', { name: 'Save & Continue' }) as HTMLButtonElement).disabled).toBe(false);

    // When only X_OAUTH_CLIENT_SECRET is configured, the secret input is not required
    act(() => {
      useWizardStore.setState({
        status: { mode: 'day2', configured_keys: { X_OAUTH_CLIENT_SECRET: true } },
      });
    });
    expect((screen.getByLabelText('X OAuth Client Secret') as HTMLInputElement).required).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: 'Save & Continue' }));
    await waitFor(() => {
      expect(screen.getByText('Authorize X Accounts')).toBeTruthy();
    });

    // After save: Next App is disabled while account is syncing, and Skip App is still rendered
    const nextBtn = screen.getByRole('button', { name: 'Next App' }) as HTMLButtonElement;
    expect(nextBtn.disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Skip App' })).toBeTruthy();
    expect(screen.getByText('Waiting for the X connector to finish syncing…')).toBeTruthy();

    // Once registered (but unconnected), footer hint prompts authorization
    act(() => {
      useWizardStore.setState({
        status: {
          mode: 'day2',
          configured_keys: { X_OAUTH_CLIENT_SECRET: true },
          oauth_status: { providers: [{ provider: 'x', account: 'main', connected: false }] },
        },
      });
    });
    expect(nextBtn.disabled).toBe(true);
    expect(
      screen.getByText('Authorize all X accounts above to continue, or click Skip App.'),
    ).toBeTruthy();

    // Once connected, Next App unlocks and Skip App disappears
    act(() => {
      useWizardStore.setState({
        status: {
          mode: 'day2',
          configured_keys: { X_OAUTH_CLIENT_SECRET: true },
          oauth_status: { providers: [{ provider: 'x', account: 'main', connected: true }] },
        },
      });
    });
    expect(nextBtn.disabled).toBe(false);
    expect(screen.queryByRole('button', { name: 'Skip App' })).toBeNull();
    expect(
      screen.queryByText('Authorize all X accounts above to continue, or click Skip App.'),
    ).toBeNull();
  });

  it('refreshes status on mount and updates Google, X, and Twilio URLs when funnel_fqdn changes without reload', async () => {
    const getStatus = vi.fn().mockResolvedValue({
      mode: 'day2',
      funnel_fqdn: 'fresh.tail123.ts.net',
      configured_keys: {},
    });
    useWizardStore.setState({
      apiClient: makeMockClient({ getStatus }),
      status: {
        mode: 'day2',
        funnel_fqdn: 'stale.tail123.ts.net',
        configured_keys: {},
      },
      selectedAddons: ['google', 'x', 'twilio'],
      addonQueueIndex: 0,
      savedAddons: {},
      addonDrafts: {
        x: {
          clientId: 'x-cid',
          callbackBaseUrl: 'https://stale.tail123.ts.net',
          accounts: [{ id: 1, alias: 'main', scopes: 'tweet.read', watchEvents: false }],
        },
        twilio: {
          accountSid: 'AC123',
          fromNumber: '+15551234567',
          webhookBaseUrl: 'https://stale.tail123.ts.net',
          smsAllowlist: '',
        },
      },
    });

    render(<AddonConfigStep />);

    await waitFor(() => {
      expect(getStatus).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(screen.getByText('https://fresh.tail123.ts.net/oauth2callback')).toBeTruthy();
    });

    // Switch to X tab -> callback URL immediately reflects fresh funnel_fqdn and updates draft.
    fireEvent.click(screen.getByRole('button', { name: 'X' }));
    await waitFor(() => {
      expect(screen.getByText('https://fresh.tail123.ts.net/oauth/x/callback')).toBeTruthy();
    });
    expect(useWizardStore.getState().addonDrafts.x?.callbackBaseUrl).toBe(
      'https://fresh.tail123.ts.net',
    );

    // Switch to Twilio tab -> untouched webhook draft updates to fresh funnel_fqdn.
    fireEvent.click(screen.getByRole('button', { name: 'Twilio' }));
    await waitFor(() => {
      expect(useWizardStore.getState().addonDrafts.twilio?.webhookBaseUrl).toBe(
        'https://fresh.tail123.ts.net',
      );
    });
  });

  it('blocks progression when Bluesky has no accounts or Google is waiting', () => {
    const baseState = {
      currentAddon: 'bluesky',
      isLastInQueue: true,
      submitStateKind: 'idle' as const,
      configuredKeys: {},
      googleClientId: 'cid',
      googleClientSecret: 'csec',
      googleOAuthConnected: false,
      bskyAccounts: [],
      xClientId: '',
      xClientSecret: '',
      validXCallbackBase: null,
      xAccounts: [],
      activeXAccounts: [],
      hasUnconnectedXAccount: false,
      haToken: '',
      cfToken: '',
      twilioAccountSid: '',
      twilioAuthToken: '',
      twilioFromNumber: '',
      funnelBaseUrl: '',
      twilioWebhookBaseUrl: '',
      twilioGeminiApiKey: '',
    };

    expect(getAddonProgressionBlocker(baseState)).toContain(
      'Add at least one Bluesky account to continue, or click Skip to Finish.',
    );
    expect(
      getAddonProgressionBlocker({
        ...baseState,
        currentAddon: 'google',
        googleWaiting: true,
      }),
    ).toBe('Waiting for the Google connector to finish starting…');
  });
});
