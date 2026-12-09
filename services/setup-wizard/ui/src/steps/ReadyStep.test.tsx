import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SetupApiClient } from '../api/client';
import { useWizardStore } from '../store/wizardStore';
import ReadyStep from './ReadyStep';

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
    ...overrides,
  };
}

describe('ReadyStep', () => {
  beforeEach(() => {
    useWizardStore.setState({
      apiClient: makeMockClient(),
      assistantName: 'Nova',
      discordChannelId: '',
      currentStep: 7,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders personalized heading and original onboarding starter prompt with @-mention and copy confirmation', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });
    useWizardStore.setState({
      status: {
        mode: 'day2',
        discord_bot: {
          id: '12345',
          username: 'SulettaBot',
        },
      },
    });

    render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova is ready!' })).toBeTruthy();
    expect(screen.getByText(/Hey @SulettaBot! I just finished setting you up\. Walk me through what you can help with/)).toBeTruthy();
    expect(screen.queryByLabelText('Timezone')).toBeNull();
    expect(screen.queryByLabelText('Discord Channel ID')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Set Channel ID in Step 2' }));
    expect(useWizardStore.getState().currentStep).toBe(2);

    fireEvent.click(screen.getByRole('button', { name: 'Copy Starter Message' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('Hey @SulettaBot! I just finished setting you up.'));
  });

  it('reuses default Discord channel ID across test turn and toggled starter routines', async () => {
    const client = makeMockClient();
    useWizardStore.setState({ apiClient: client, discordChannelId: '111222333' });

    render(<ReadyStep />);

    expect(screen.getByText('111222333')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));
    await waitFor(() => {
      expect(screen.getByText(/Test message queued for channel 111222333/)).toBeTruthy();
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

    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));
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
    expect(useWizardStore.getState().currentStep).toBe(5);
  });

  it('shows loading states and handles non-enqueued test turn response', async () => {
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

    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));
    expect(screen.getByRole('button', { name: 'Sending...' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Enable Selected Routines' }));
    expect(screen.getByRole('button', { name: 'Enabling...' })).toBeTruthy();

    resolveTurn({ enqueued: false, status: 'skipped_active', channel_id: '111' });
    resolveHb({ cluster_heartbeat_status: 'already_exists' });

    await waitFor(() => {
      expect(screen.getByText('Test turn returned status: skipped_active.')).toBeTruthy();
      expect(screen.getByText('System health alerts: already_exists.')).toBeTruthy();
    });
  });

  it('shows an error banner when clipboard copy fails or is unavailable', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
    });

    render(<ReadyStep />);
    fireEvent.click(screen.getByRole('button', { name: 'Copy Starter Message' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Unable to copy to clipboard');
    });
    expect(screen.queryByRole('button', { name: 'Copied!' })).toBeNull();
  });
});
