import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import ReadyStep from './ReadyStep';

function makeMockClient(overrides: Partial<SetupApiClient> = {}): SetupApiClient {
  return {
    getStatus: vi.fn(),
    verifyDiscord: vi.fn(),
    resolveDiscordChannel: vi.fn(),
    listDiscordChannels: vi.fn(),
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
    configureAddon: vi.fn(),
    runTestTurn: vi.fn().mockResolvedValue({
      enqueued: true,
      status: 'queued',
      channel_id: '111222333',
    }),
    provisionClusterHeartbeat: vi.fn().mockResolvedValue({
      cluster_heartbeat_status: 'provisioned',
    }),
    provisionMorningBrief: vi.fn().mockResolvedValue({
      status: 'created',
    }),
    getWebhookStatus: vi.fn(),
    syncWebhooks: vi.fn(),
    ...overrides,
  };
}

describe('ReadyStep', () => {
  beforeEach(() => {
    useWizardStore.setState({
      apiClient: makeMockClient(),
      assistantName: 'Nova',
      discordChannelId: '',
      discordChannelName: '',
      currentStep: 8,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders personalized heading, onboarding kickoff framing, and omits old starter prompt box', () => {
    render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova is ready!' })).toBeTruthy();
    expect(screen.getByText('Start Onboarding Chat in Discord')).toBeTruthy();
    expect(screen.getByText(/Start an onboarding chat in Discord or enable starter routines below\./)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Copy Starter Message' })).toBeNull();
    expect(screen.queryByText(/I just finished setting you up\. Walk me through/)).toBeNull();
    expect(screen.queryByLabelText('Timezone')).toBeNull();
    expect(screen.queryByLabelText('Discord Channel ID')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Set Channel ID in Step 2' }));
    expect(useWizardStore.getState().currentStep).toBe(2);
  });

  it('reuses default Discord channel ID across onboarding kickoff and toggled starter routines', async () => {
    const client = makeMockClient();
    useWizardStore.setState({ apiClient: client, discordChannelId: '111222333' });

    render(<ReadyStep />);

    expect(screen.getByText('111222333')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Start Onboarding Chat' }));
    await waitFor(() => {
      expect(screen.getByText(/Onboarding chat started in channel 111222333/)).toBeTruthy();
    });
    expect(client.runTestTurn).toHaveBeenCalledWith('111222333');

    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));
    await waitFor(() => {
      expect(screen.getByText('System health alerts: provisioned · Morning brief: created.')).toBeTruthy();
    });
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledWith('111222333', expect.any(String));
    expect(client.provisionMorningBrief).toHaveBeenCalledWith('111222333', expect.any(String), 'Nova');

    // Toggle off morning brief and health alerts individually
    const hbToggle = screen.getByLabelText(/System Health Alerts/);
    const briefToggle = screen.getByLabelText(/Morning Brief/);
    fireEvent.click(briefToggle);
    fireEvent.click(hbToggle);
    expect((screen.getByRole('button', { name: 'Enable Selected Routines' }) as HTMLButtonElement).disabled).toBe(true);

    // Re-enable only morning brief
    fireEvent.click(briefToggle);
    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));
    await waitFor(() => {
      expect(screen.getByText('Morning brief: created.')).toBeTruthy();
    });
  });

  it('displays error banners when actions fail and supports Back navigation', async () => {
    useWizardStore.setState({
      apiClient: makeMockClient({
        runTestTurn: vi.fn().mockRejectedValue(new Error('Eri offline')),
        provisionClusterHeartbeat: vi.fn().mockRejectedValue(new Error('Haro unreachable')),
      }),
      discordChannelId: '111',
    });

    render(<ReadyStep />);

    fireEvent.click(screen.getByRole('button', { name: 'Start Onboarding Chat' }));
    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));

    await waitFor(() => {
      const alerts = screen.getAllByRole('alert');
      expect(alerts).toHaveLength(2);
      expect(alerts[0]?.textContent).toContain('Eri offline');
      expect(alerts[1]?.textContent).toContain('System health alerts failed: Haro unreachable');
      expect(alerts[1]?.textContent).toContain('Morning brief: created');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Change' }));
    expect(useWizardStore.getState().currentStep).toBe(2);

    fireEvent.click(screen.getByRole('button', { name: 'Connect more apps' }));
    expect(useWizardStore.getState().currentStep).toBe(6);
  });

  it('shows loading states and handles non-enqueued onboarding kickoff response', async () => {
    let resolveTurn!: (v: { enqueued: boolean; status: string; channel_id: string }) => void;
    let resolveHb!: (v: { cluster_heartbeat_status: string }) => void;

    useWizardStore.setState({
      apiClient: makeMockClient({
        runTestTurn: vi.fn().mockImplementation(() => new Promise((r) => { resolveTurn = r; })),
        provisionClusterHeartbeat: vi.fn().mockImplementation(() => new Promise((r) => { resolveHb = r; })),
      }),
      discordChannelId: '111',
    });

    render(<ReadyStep />);

    fireEvent.click(screen.getByLabelText(/Morning Brief/));

    fireEvent.click(screen.getByRole('button', { name: 'Start Onboarding Chat' }));
    expect(screen.getByRole('button', { name: 'Starting...' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));
    expect(screen.getByRole('button', { name: 'Enabling...' })).toBeTruthy();

    resolveTurn({ enqueued: false, status: 'skipped_active', channel_id: '111' });
    resolveHb({ cluster_heartbeat_status: 'already_exists' });

    await waitFor(() => {
      expect(screen.getByText('Onboarding chat returned status: skipped_active.')).toBeTruthy();
      expect(screen.getByText('System health alerts: already_exists.')).toBeTruthy();
    });
  });

  it('displays resolved #channel-name across descriptions, meta row, and onboarding banner', async () => {
    const client = makeMockClient();
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Nova',
      discordChannelId: '111222333444555666',
      discordChannelName: '#suletta-dev',
    });

    render(<ReadyStep />);

    expect(
      screen.getByText(
        'Nova will introduce itself in #suletta-dev, walk through routines and apps, and personalize its tone.',
      ),
    ).toBeTruthy();
    const channelEl = screen.getByText('#suletta-dev');
    expect(channelEl.tagName).toBe('STRONG');
    expect(channelEl.getAttribute('title')).toBe('111222333444555666');
    expect(
      screen.getByText('Toggle the background routines you want delivered to #suletta-dev.'),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Start Onboarding Chat' }));
    await waitFor(() => {
      expect(screen.getByText('Onboarding chat started in #suletta-dev (queued).')).toBeTruthy();
    });
  });

  it('shows setup saved framing, Step 3 guidance, and handles deferred routines during first_boot when cluster is not ready', async () => {
    const client = makeMockClient({
      provisionClusterHeartbeat: vi.fn().mockResolvedValue({
        cluster_heartbeat_status: 'deferred',
      }),
      provisionMorningBrief: vi.fn().mockResolvedValue({
        status: 'deferred',
      }),
    });
    useWizardStore.setState({
      apiClient: client,
      assistantName: 'Nova',
      discordChannelId: '111222333',
      status: {
        mode: 'first_boot',
        mode_info: { mode: 'first_boot', has_git_repository: false },
        cluster: { pods_ready: 0, pods_total: 0 },
      },
    });

    render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova setup saved' })).toBeTruthy();
    expect(
      screen.getByText(
        'Finish linking your config repository or wait for core cluster services to finish starting before launching onboarding chat and routines.',
      ),
    ).toBeTruthy();
    expect(
      screen.getByText(
        'Your config repository is not linked yet. Link it in Step 3 so core cluster services can start.',
      ),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));
    await waitFor(() => {
      expect(screen.getByText('System health alerts: deferred · Morning brief: deferred.')).toBeTruthy();
    });
    expect(screen.queryByRole('alert')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Link Config Repo in Step 3' }));
    expect(useWizardStore.getState().currentStep).toBe(3);
  });

  it('shows cluster starting banner without Step 3 button when repo is linked in first_boot', () => {
    useWizardStore.setState({
      assistantName: 'Nova',
      status: {
        mode: 'first_boot',
        mode_info: { mode: 'first_boot', has_git_repository: true },
        cluster: { pods_ready: 1, pods_total: 4 },
      },
    });

    render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova setup saved' })).toBeTruthy();
    expect(
      screen.getByText(
        'Core cluster services are still starting up. Onboarding chat and routines will activate once services are ready.',
      ),
    ).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Link Config Repo in Step 3' })).toBeNull();
  });
});
