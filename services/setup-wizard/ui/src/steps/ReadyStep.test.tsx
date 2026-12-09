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
      currentStep: 7,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('renders personalized heading and starter prompt with copy confirmation', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });

    render(<ReadyStep />);

    expect(screen.getByRole('heading', { name: 'Nova is ready!' })).toBeTruthy();
    expect(screen.getByText(/Verify your live connection in Discord/)).toBeTruthy();
    expect(screen.getByText(/@Nova Give me a quick cluster health check/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Copy Starter Message' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeTruthy();
    });
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('@Nova'));
  });

  it('runs test turn, cluster heartbeat, and morning brief actions with status feedback', async () => {
    const client = makeMockClient();
    useWizardStore.setState({ apiClient: client });

    render(<ReadyStep />);

    fireEvent.change(screen.getByLabelText('Discord Channel ID'), { target: { value: '111222333' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));
    await waitFor(() => {
      expect(screen.getByText(/Test message queued for channel 111222333/)).toBeTruthy();
    });
    expect(client.runTestTurn).toHaveBeenCalledWith('111222333');

    fireEvent.change(screen.getByLabelText('System Channel ID'), { target: { value: '444555666' } });
    const tzInputs = screen.getAllByLabelText('Timezone');
    fireEvent.change(tzInputs[0]!, { target: { value: 'UTC' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Cluster Heartbeat' }));
    await waitFor(() => {
      expect(screen.getByText('Cluster heartbeat status: provisioned.')).toBeTruthy();
    });
    expect(client.provisionClusterHeartbeat).toHaveBeenCalledWith('444555666', 'UTC');

    fireEvent.change(screen.getByLabelText('Brief Channel ID'), { target: { value: '777888999' } });
    fireEvent.change(tzInputs[1]!, { target: { value: 'America/New_York' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Morning Brief' }));
    await waitFor(() => {
      expect(screen.getByText('Morning brief status: created.')).toBeTruthy();
    });
    expect(client.provisionMorningBrief).toHaveBeenCalledWith('777888999', 'America/New_York', 'Nova');
  });

  it('displays error banners when actions fail and supports Back navigation', async () => {
    useWizardStore.setState({
      apiClient: makeMockClient({
        runTestTurn: vi.fn().mockRejectedValue(new Error('Eri offline')),
        provisionClusterHeartbeat: vi.fn().mockRejectedValue(new Error('Haro unreachable')),
        provisionMorningBrief: vi.fn().mockRejectedValue(new Error('Invalid timezone')),
      }),
    });

    render(<ReadyStep />);

    fireEvent.change(screen.getByLabelText('Discord Channel ID'), { target: { value: '111' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));

    fireEvent.change(screen.getByLabelText('System Channel ID'), { target: { value: '222' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Cluster Heartbeat' }));

    fireEvent.change(screen.getByLabelText('Brief Channel ID'), { target: { value: '333' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Morning Brief' }));

    await waitFor(() => {
      const alerts = screen.getAllByRole('alert');
      expect(alerts).toHaveLength(3);
      expect(alerts[0]?.textContent).toContain('Eri offline');
      expect(alerts[1]?.textContent).toContain('Haro unreachable');
      expect(alerts[2]?.textContent).toContain('Invalid timezone');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Connect more apps' }));
    expect(useWizardStore.getState().currentStep).toBe(5);
  });

  it('shows loading states and handles non-enqueued test turn response', async () => {
    let resolveTurn!: (v: { enqueued: boolean; status: string; channel_id: string }) => void;
    let resolveHb!: (v: { cluster_heartbeat_status: string }) => void;
    let resolveBrief!: (v: { status: string }) => void;

    useWizardStore.setState({
      apiClient: makeMockClient({
        runTestTurn: vi.fn().mockImplementation(() => new Promise((r) => { resolveTurn = r; })),
        provisionClusterHeartbeat: vi.fn().mockImplementation(() => new Promise((r) => { resolveHb = r; })),
        provisionMorningBrief: vi.fn().mockImplementation(() => new Promise((r) => { resolveBrief = r; })),
      }),
    });

    render(<ReadyStep />);

    fireEvent.change(screen.getByLabelText('Discord Channel ID'), { target: { value: '111' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send Test Turn' }));
    expect(screen.getByRole('button', { name: 'Sending...' })).toBeTruthy();

    fireEvent.change(screen.getByLabelText('System Channel ID'), { target: { value: '222' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Cluster Heartbeat' }));

    fireEvent.change(screen.getByLabelText('Brief Channel ID'), { target: { value: '333' } });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Morning Brief' }));
    expect(screen.getAllByRole('button', { name: 'Enabling...' })).toHaveLength(2);

    resolveTurn({ enqueued: false, status: 'skipped_active', channel_id: '111' });
    resolveHb({ cluster_heartbeat_status: 'already_exists' });
    resolveBrief({ status: 'already_exists' });

    await waitFor(() => {
      expect(screen.getByText('Test turn returned status: skipped_active.')).toBeTruthy();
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
