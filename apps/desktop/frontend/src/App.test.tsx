import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import {
  parseDesktopPrefs,
  parseProgressEvent,
  parseResourceProfile,
  parseVMStatus,
  parseVersionInfo,
} from './bridge';
import { useDesktopStore } from './store/desktopStore';
import type {
  DesktopBridge,
  DesktopPrefs,
  ProgressEvent,
  ResourceProfile,
  ServiceSnapshot,
  VMStatus,
  VersionInfo,
} from './types';

function createMockBridge(
  initialStatus: VMStatus = { state: 'running' },
  initialVersion: VersionInfo = { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
  initialPrefs: DesktopPrefs = { launch_at_login: false, auto_start_vm: false },
  initialSnapshot?: ServiceSnapshot,
) {
  let handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent | null) => void;
    onProfile: (profile: ResourceProfile) => void;
  } | null = null;

  const snapshot: ServiceSnapshot = initialSnapshot ?? {
    status: initialStatus,
    profile: initialPrefs.resource_profile ?? 'standard',
    supports_resource_profile: true,
  };

  const bridge: DesktopBridge = {
    getStatus: vi.fn(async () => initialStatus),
    getSnapshot: vi.fn(async () => snapshot),
    start: vi.fn(async () => undefined),
    stop: vi.fn(async () => undefined),
    restart: vi.fn(async () => undefined),
    reset: vi.fn(async () => undefined),
    openSetupWizard: vi.fn(async () => 'http://127.0.0.1:30090/?token=test'),
    openConsole: vi.fn(async () => 'http://127.0.0.1:30080/console/'),
    getLogs: vi.fn(async () => ['k3s ready', 'aerial-eri healthy']),
    setResourceProfile: vi.fn(async () => undefined),
    getVersionInfo: vi.fn(async () => initialVersion),
    repullVMImage: vi.fn(async () => undefined),
    cancelOperation: vi.fn(async () => true),
    getPreferences: vi.fn(async () => initialPrefs),
    setPreferences: vi.fn(async (prefs: DesktopPrefs) => prefs),
    hide: vi.fn(async () => undefined),
    quit: vi.fn(async () => undefined),
    stopAndQuit: vi.fn(async () => undefined),
    checkForUpdate: vi.fn(async () => ({
      current_version: initialVersion.desktop_version,
      update_available: false,
    })),
    openURL: vi.fn(async () => undefined),
    openLogFolder: vi.fn(async () => undefined),
    buildDiagnostics: vi.fn(async () => 'Aerial Desktop Diagnostics\n'),
    subscribe: vi.fn((h) => {
      handlers = h;
      return () => {
        handlers = null;
      };
    }),
  };

  return {
    bridge,
    emitProgress: (progress: ProgressEvent | null) => handlers?.onProgress(progress),
    emitStatus: (status: VMStatus) => handlers?.onStatus(status),
    emitProfile: (profile: ResourceProfile) => handlers?.onProfile(profile),
  };
}

afterEach(() => {
  cleanup();
  useDesktopStore.getState().resetStore();
});

describe('Aerial Desktop Tray App', () => {
  it('renders status, workspace actions, resource profile toggle, and lazy log drawer', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    expect(screen.getByText('Resource Profile')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Open Setup Wizard' }));
    await waitFor(() => {
      expect(bridge.openSetupWizard).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Console' }));
    await waitFor(() => {
      expect(bridge.openConsole).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /Compact/i }));
    await waitFor(() => {
      expect(bridge.setResourceProfile).toHaveBeenCalledWith('compact');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Show Logs' }));
    await waitFor(() => {
      expect(screen.getByText(/k3s ready/)).toBeTruthy();
    });
  });

  it('hides Resource Profile controls when supports_resource_profile is false', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      undefined,
      undefined,
      {
        status: { state: 'running' },
        profile: 'standard',
        supports_resource_profile: false,
      },
    );
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    expect(screen.queryByText('Resource Profile')).toBeNull();
    expect(screen.queryByRole('region', { name: 'Resource profile' })).toBeNull();
  });

  it('toggles preferences switches and persists via bridge', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
      { launch_at_login: false, auto_start_vm: true },
    );
    render(<App bridge={bridge} />);

    const launchSwitch = await screen.findByRole('switch', { name: 'Launch at Login' });
    const autoStartSwitch = screen.getByRole('switch', { name: 'Auto-start VM' });

    await waitFor(() => {
      expect(autoStartSwitch.getAttribute('aria-checked')).toBe('true');
    });
    expect(launchSwitch.getAttribute('aria-checked')).toBe('false');

    fireEvent.click(launchSwitch);
    await waitFor(() => {
      expect(bridge.setPreferences).toHaveBeenCalledWith({
        launch_at_login: true,
        auto_start_vm: true,
      });
    });
    expect(launchSwitch.getAttribute('aria-checked')).toBe('true');

    fireEvent.click(autoStartSwitch);
    await waitFor(() => {
      expect(bridge.setPreferences).toHaveBeenCalledWith({
        launch_at_login: true,
        auto_start_vm: false,
      });
    });
    expect(autoStartSwitch.getAttribute('aria-checked')).toBe('false');
  });

  it('renders version footer and dispatches Re-pull VM Image and Quit Aerial actions', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
    );
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByText('Desktop v0.2.0')).toBeTruthy();
      expect(screen.getByText('VM v0.1.0')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Re-pull VM Image' }));
    await waitFor(() => {
      expect(bridge.repullVMImage).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Quit Aerial' }));
    fireEvent.click(screen.getByRole('button', { name: 'Quit Tray Only' }));
    await waitFor(() => {
      expect(bridge.quit).toHaveBeenCalledTimes(1);
    });
  });

  it('isolates Zustand progress updates so sibling ProfileToggle does not re-render', async () => {
    const { bridge, emitProgress, emitStatus } = createMockBridge({ state: 'starting' });
    const profileRenderSpy = vi.fn();

    render(<App bridge={bridge} onProfileRender={profileRenderSpy} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Starting');
    });

    const rendersBeforeProgress = profileRenderSpy.mock.calls.length;

    act(() => {
      emitProgress({
        stage: 'downloading',
        percent: 42,
        downloaded: 420 * 1024 * 1024,
        total: 1000 * 1024 * 1024,
        message: 'Downloading Aerial VM image...',
      });
    });

    expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('42');
    expect(profileRenderSpy.mock.calls.length).toBe(rendersBeforeProgress);

    act(() => {
      emitStatus({ state: 'stopped' });
    });

    expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('42');

    act(() => {
      emitProgress(null);
    });

    expect(screen.queryByRole('progressbar')).toBeNull();
  });

  it('renders determinate download throughput, ETA, part label, and startup stepper', async () => {
    vi.useFakeTimers();
    try {
      const now = 1_700_000_030_000;
      vi.setSystemTime(now);
      const { bridge, emitProgress } = createMockBridge({ state: 'starting' });
      const profileRenderSpy = vi.fn();

      render(<App bridge={bridge} onProfileRender={profileRenderSpy} />);
      await act(async () => {
        await Promise.resolve();
      });

      const rendersBeforeProgress = profileRenderSpy.mock.calls.length;

      act(() => {
        emitProgress({
          stage: 'downloading',
          percent: 40,
          indeterminate: false,
          downloaded: 400 * 1024 * 1024,
          total: 1000 * 1024 * 1024,
          bytes_per_sec: 10 * 1024 * 1024,
          part_index: 2,
          part_count: 3,
          message: 'Downloading Aerial VM image...',
          detail: 'Downloading part 2 of 3',
          started_at: now - 15_000,
        });
      });

      expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('40');
      expect(screen.getByText('40%')).toBeTruthy();
      expect(screen.getByText(/400\.0 MiB \/ 1000\.0 MiB/)).toBeTruthy();
      expect(screen.getByText(/Part 2 of 3/)).toBeTruthy();
      expect(screen.getByText(/10\.0 MiB\/s/)).toBeTruthy();
      expect(screen.getByText(/~1m 0s left/)).toBeTruthy();
      expect(screen.getByText('15s')).toBeTruthy();
      expect(screen.getByText('Downloading part 2 of 3')).toBeTruthy();

      const steps = screen.getAllByRole('listitem');
      expect(steps).toHaveLength(3);
      expect(steps[0]?.getAttribute('data-step-state')).toBe('active');
      expect(steps[1]?.getAttribute('data-step-state')).toBe('pending');
      expect(steps[2]?.getAttribute('data-step-state')).toBe('pending');

      act(() => {
        vi.advanceTimersByTime(3000);
      });

      expect(screen.getByText('18s')).toBeTruthy();
      expect(profileRenderSpy.mock.calls.length).toBe(rendersBeforeProgress);
    } finally {
      vi.useRealTimers();
    }
  });

  it('renders indeterminate boot and cluster phases with stepper and omits stepper for stopping', async () => {
    const { bridge, emitProgress } = createMockBridge({ state: 'starting' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Starting');
    });

    act(() => {
      emitProgress({
        stage: 'booting',
        percent: 0,
        indeterminate: true,
        message: 'Booting Aerial VM...',
        detail: 'Waiting for the essential requirement 2 of 4: usernet',
      });
    });

    const bar = screen.getByRole('progressbar');
    expect(bar.getAttribute('aria-valuenow')).toBeNull();
    expect(screen.queryByText('0%')).toBeNull();
    expect(screen.queryByText('100%')).toBeNull();
    expect(screen.getByText('Waiting for the essential requirement 2 of 4: usernet')).toBeTruthy();

    let steps = screen.getAllByRole('listitem');
    expect(steps[0]?.getAttribute('data-step-state')).toBe('done');
    expect(steps[1]?.getAttribute('data-step-state')).toBe('active');
    expect(steps[2]?.getAttribute('data-step-state')).toBe('pending');

    act(() => {
      emitProgress({
        stage: 'waiting_cluster',
        percent: 0,
        indeterminate: true,
        message: 'Waiting for Aerial cluster...',
        detail: 'Checking setup-wizard readiness',
      });
    });

    steps = screen.getAllByRole('listitem');
    expect(steps[0]?.getAttribute('data-step-state')).toBe('done');
    expect(steps[1]?.getAttribute('data-step-state')).toBe('done');
    expect(steps[2]?.getAttribute('data-step-state')).toBe('active');

    act(() => {
      emitProgress({
        stage: 'stopping',
        percent: 0,
        indeterminate: true,
        message: 'Stopping Aerial VM...',
      });
    });

    expect(screen.queryByRole('list', { name: 'Startup phases' })).toBeNull();
    expect(screen.getByText('Stopping Aerial VM...')).toBeTruthy();
  });

  it('uses inline non-blocking reset confirmation', async () => {
    const { bridge } = createMockBridge({ state: 'stopped' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Stopped');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(screen.getByText('Delete local VM state?')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Reset' }));
    await waitFor(() => {
      expect(bridge.reset).toHaveBeenCalledTimes(1);
    });
  });

  it('parses bridge payloads defensively', () => {
    expect(parseVMStatus(null)).toEqual({ state: 'not_installed' });
    expect(parseVMStatus({ state: 'running', cpus: 4 })).toEqual({ state: 'running', cpus: 4 });
    expect(parseProgressEvent({ stage: 'downloading', percent: 150 })).toEqual({
      stage: 'downloading',
      percent: 100,
    });
    expect(parseProgressEvent('bad')).toBeNull();
    expect(parseResourceProfile({ profile: 'compact' })).toBe('compact');
    expect(parseResourceProfile('unknown')).toBeNull();
    expect(parseVersionInfo({ desktop_version: 'v0.2.0', vm_version: 'v0.1.0' })).toEqual({
      desktop_version: 'v0.2.0',
      vm_version: 'v0.1.0',
    });
    expect(parseVersionInfo(null)).toEqual({ desktop_version: 'dev', vm_version: 'dev' });
    expect(parseDesktopPrefs({ launch_at_login: true, auto_start_vm: false })).toEqual({
      launch_at_login: true,
      auto_start_vm: false,
    });
    expect(parseDesktopPrefs(null)).toEqual({ launch_at_login: false, auto_start_vm: false });
  });

  it('handles start, stop, restart, and error display', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    (bridge.stop as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('stop failed'));
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('stop failed');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
    await waitFor(() => {
      expect(bridge.restart).toHaveBeenCalledTimes(1);
    });
  });

  it('renders First-Time Install hero for not_installed and omits workspace, reset, and re-pull', async () => {
    const { bridge } = createMockBridge({ state: 'not_installed' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Not Installed');
    });

    expect(screen.getByRole('region', { name: 'First-time install' })).toBeTruthy();
    expect(screen.getByText('First-Time Install')).toBeTruthy();
    expect(screen.getByText('One-time · ~2–5 min')).toBeTruthy();
    expect(
      screen.getByText(
        'Downloads the VM image and initializes your local cluster. Future starts are much faster.',
      ),
    ).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Install Aerial' })).toBeTruthy();

    expect(screen.queryByText('Workspace')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Open Setup Wizard' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Open Console' })).toBeNull();
    expect(screen.queryByText('Cluster Controls')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Re-pull VM Image' })).toBeNull();

    expect(screen.getByText('Resource Profile')).toBeTruthy();
    expect(screen.getByText('Preferences')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Show Logs' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Quit Aerial' })).toBeTruthy();
  });

  it('shows Installing state while Install Aerial is pending and transitions to Running Workspace', async () => {
    let resolveStart: (() => void) | null = null;
    let currentStatus: VMStatus = { state: 'not_installed' };
    const { bridge } = createMockBridge(currentStatus);
    (bridge.getStatus as ReturnType<typeof vi.fn>).mockImplementation(async () => currentStatus);
    (bridge.start as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveStart = () => {
            currentStatus = { state: 'running' };
            resolve();
          };
        }),
    );

    render(<App bridge={bridge} />);

    const installBtn = await screen.findByRole('button', { name: 'Install Aerial' });
    fireEvent.click(installBtn);

    expect(bridge.start).toHaveBeenCalledTimes(1);
    const statusBadge = screen.getByRole('status');
    expect(statusBadge.textContent).toContain('Installing');
    expect(statusBadge.getAttribute('data-state')).toBe('starting');

    const busyBtn = screen.getByRole('button', { name: 'Installing...' });
    expect((busyBtn as HTMLButtonElement).disabled).toBe(true);

    await act(async () => {
      resolveStart?.();
    });

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    expect(screen.queryByText('First-Time Install')).toBeNull();
    expect(screen.getByText('Workspace')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Open Setup Wizard' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Open Console' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy();
  });

  it('renders Start Cluster, Reset, and Re-pull VM Image for stopped state without Workspace or First-Time Install', async () => {
    const { bridge } = createMockBridge({ state: 'stopped' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Stopped');
    });

    expect(screen.getByText('Cluster Controls')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Start Cluster' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Reset' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Re-pull VM Image' })).toBeTruthy();

    expect(screen.queryByText('Workspace')).toBeNull();
    expect(screen.queryByText('First-Time Install')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Restart' })).toBeNull();
  });

  it('renders header Hide button, keeps it enabled while busy, and handles click and Escape', async () => {
    let resolveStart: (() => void) | null = null;
    const { bridge } = createMockBridge({ state: 'not_installed' });
    (bridge.start as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveStart = resolve;
        }),
    );

    render(<App bridge={bridge} />);

    const hideBtn = await screen.findByRole('button', { name: 'Hide to menu bar' });
    expect(hideBtn.textContent).toContain('Hide');
    expect((hideBtn as HTMLButtonElement).disabled).toBe(false);

    // Clicking Install makes the app busy, but Hide stays enabled.
    fireEvent.click(screen.getByRole('button', { name: 'Install Aerial' }));
    expect((screen.getByRole('button', { name: 'Installing...' }) as HTMLButtonElement).disabled).toBe(true);
    expect((hideBtn as HTMLButtonElement).disabled).toBe(false);

    fireEvent.click(hideBtn);
    await waitFor(() => {
      expect(bridge.hide).toHaveBeenCalledTimes(1);
    });

    await act(async () => {
      resolveStart?.();
    });
  });

  it('dismisses confirmReset on Escape before hiding to menu bar', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(screen.getByRole('region', { name: 'Confirm reset' })).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('region', { name: 'Confirm reset' })).toBeNull();
    expect(bridge.hide).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => {
      expect(bridge.hide).toHaveBeenCalledTimes(1);
    });
  });

  it('shows Checking... and suppresses First-Time Install flash before initial status resolves', async () => {
    let resolveStatus: ((st: VMStatus) => void) | null = null;
    let resolveSnapshot: ((snap: ServiceSnapshot) => void) | null = null;
    const { bridge } = createMockBridge({ state: 'running' });
    (bridge.getStatus as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<VMStatus>((resolve) => {
          resolveStatus = resolve;
        }),
    );
    (bridge.getSnapshot as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<ServiceSnapshot>((resolve) => {
          resolveSnapshot = resolve;
        }),
    );

    render(<App bridge={bridge} />);

    expect(screen.getByRole('status').textContent).toContain('Checking...');
    expect(screen.getByRole('status').getAttribute('data-state')).toBe('checking');
    expect(screen.queryByText('First-Time Install')).toBeNull();
    expect(screen.queryByText('Cluster Controls')).toBeNull();

    await act(async () => {
      resolveSnapshot?.({
        status: { state: 'running' },
        profile: 'standard',
        supports_resource_profile: true,
      });
      resolveStatus?.({ state: 'running' });
    });

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });
    expect(screen.getByText('Workspace')).toBeTruthy();
  });

  it('hydrates profile, progress, and active_op from snapshot on mount and clears hydrated busyAction on terminal status', async () => {
    const { bridge, emitStatus } = createMockBridge(
      { state: 'starting' },
      { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
      { launch_at_login: false, auto_start_vm: true, resource_profile: 'compact' },
      {
        status: { state: 'starting' },
        profile: 'compact',
        supports_resource_profile: true,
        progress: {
          stage: 'downloading',
          percent: 65,
          indeterminate: false,
          downloaded: 650 * 1024 * 1024,
          total: 1000 * 1024 * 1024,
          message: 'Downloading Aerial VM image...',
        },
        active_op: 'start',
      },
    );

    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('65');
    });

    const compactBtn = screen.getByRole('button', { name: /Compact/i });
    expect(compactBtn.getAttribute('aria-pressed')).toBe('true');
    expect((compactBtn as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Starting...' })).toBeTruthy();

    act(() => {
      emitStatus({ state: 'running', cpus: 2, memory_gib: 8 });
    });

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });
    expect(useDesktopStore.getState().busyAction).toBeNull();
    expect((screen.getByRole('button', { name: /Compact/i }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('exits Checking... state and shows error banner if initial status and snapshot both fail', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    (bridge.getSnapshot as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('backend unavailable'));
    (bridge.getStatus as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('backend unavailable'));

    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('backend unavailable');
    });
    expect(screen.getByRole('status').textContent).not.toContain('Checking...');
    expect(screen.getByRole('button', { name: 'Install Aerial' })).toBeTruthy();
  });

  it('preserves hydrated repull busyAction when mount getStatus resolves running and clears on progress null', async () => {
    const { bridge, emitProgress } = createMockBridge(
      { state: 'running', cpus: 4, memory_gib: 10 },
      { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
      { launch_at_login: false, auto_start_vm: false },
      {
        status: { state: 'running', cpus: 4, memory_gib: 10 },
        profile: 'standard',
        supports_resource_profile: true,
        progress: {
          stage: 'downloading',
          percent: 30,
          indeterminate: false,
          downloaded: 300 * 1024 * 1024,
          total: 1000 * 1024 * 1024,
          message: 'Re-pulling VM image...',
        },
        active_op: 'repull',
      },
    );

    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Re-pulling...' })).toBeTruthy();
    });
    expect(useDesktopStore.getState().busyAction).toBe('repull');
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(true);

    act(() => {
      emitProgress(null);
    });

    await waitFor(() => {
      expect(useDesktopStore.getState().busyAction).toBeNull();
    });
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('decouples Open Setup Wizard and Open Console from busyAction and preserves progress', async () => {
    let resolveWizard: ((url: string) => void) | null = null;
    const { bridge, emitProgress } = createMockBridge({ state: 'running' });
    (bridge.openSetupWizard as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<string>((resolve) => {
          resolveWizard = resolve;
        }),
    );

    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    act(() => {
      emitProgress({
        stage: 'downloading',
        percent: 55,
        indeterminate: false,
        downloaded: 550 * 1024 * 1024,
        total: 1000 * 1024 * 1024,
        message: 'Background task...',
      });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Setup Wizard' }));

    expect(useDesktopStore.getState().busyAction).toBeNull();
    expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('55');

    await act(async () => {
      resolveWizard?.('http://127.0.0.1:30090/');
    });

    expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('55');
  });

  it('keeps Quit Aerial enabled while a lifecycle action is busy', async () => {
    let resolveStart: (() => void) | null = null;
    const { bridge } = createMockBridge({ state: 'stopped' });
    (bridge.start as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveStart = resolve;
        }),
    );

    render(<App bridge={bridge} />);

    const startBtn = await screen.findByRole('button', { name: 'Start Cluster' });
    fireEvent.click(startBtn);

    expect((screen.getByRole('button', { name: 'Starting...' }) as HTMLButtonElement).disabled).toBe(true);
    const quitBtn = screen.getByRole('button', { name: 'Quit Aerial' }) as HTMLButtonElement;
    expect(quitBtn.disabled).toBe(false);

    fireEvent.click(quitBtn);
    await waitFor(() => {
      expect(bridge.quit).toHaveBeenCalledTimes(1);
    });

    await act(async () => {
      resolveStart?.();
    });
  });

  it('shows restart-required hint when resource profile differs from running VM specs', async () => {
    const { bridge } = createMockBridge({
      state: 'running',
      cpus: 4,
      memory_gib: 10,
    });

    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    expect(screen.queryByText('Restart cluster to apply new profile')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Compact/i }));

    await waitFor(() => {
      expect(screen.getByText('Restart cluster to apply new profile')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: /Standard/i }));

    await waitFor(() => {
      expect(screen.queryByText('Restart cluster to apply new profile')).toBeNull();
    });
  });

  it('cancels an in-flight install via ProgressBanner Cancel button and suppresses the error banner', async () => {
    let rejectStart: ((err: Error) => void) | null = null;
    const { bridge, emitProgress } = createMockBridge({ state: 'not_installed' });
    (bridge.start as ReturnType<typeof vi.fn>).mockImplementation(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectStart = reject;
        }),
    );

    render(<App bridge={bridge} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Install Aerial' }));

    act(() => {
      emitProgress({
        stage: 'downloading',
        percent: 35,
        indeterminate: false,
        downloaded: 350 * 1024 * 1024,
        total: 1000 * 1024 * 1024,
        message: 'Downloading Aerial VM image...',
      });
    });

    const cancelBtn = screen.getByRole('button', { name: 'Cancel' });
    fireEvent.click(cancelBtn);

    expect(bridge.cancelOperation).toHaveBeenCalledTimes(1);
    const cancellingBtn = screen.getByRole('button', { name: 'Cancelling...' }) as HTMLButtonElement;
    expect(cancellingBtn.disabled).toBe(true);

    await act(async () => {
      rejectStart?.(new Error('context canceled'));
    });

    await waitFor(() => {
      expect(useDesktopStore.getState().busyAction).toBeNull();
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });

  it('auto-opens Setup Wizard after first-time install but not after regular start', async () => {
    let currentStatus: VMStatus = { state: 'not_installed' };
    const { bridge } = createMockBridge(currentStatus);
    (bridge.getStatus as ReturnType<typeof vi.fn>).mockImplementation(async () => currentStatus);
    (bridge.start as ReturnType<typeof vi.fn>).mockImplementation(async () => {
      currentStatus = { state: 'running' };
    });

    render(<App bridge={bridge} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Install Aerial' }));

    await waitFor(() => {
      expect(bridge.openSetupWizard).toHaveBeenCalledTimes(1);
    });

    cleanup();
    useDesktopStore.getState().resetStore();

    let stoppedStatus: VMStatus = { state: 'stopped' };
    const regular = createMockBridge(stoppedStatus);
    (regular.bridge.getStatus as ReturnType<typeof vi.fn>).mockImplementation(
      async () => stoppedStatus,
    );
    (regular.bridge.start as ReturnType<typeof vi.fn>).mockImplementation(async () => {
      stoppedStatus = { state: 'running' };
    });

    render(<App bridge={regular.bridge} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Start Cluster' }));

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });
    expect(regular.bridge.openSetupWizard).not.toHaveBeenCalled();
  });

  it('dismisses the error banner when clicking the dismiss button', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    (bridge.stop as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('stop failed'));
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('stop failed');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss error' }));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('prompts Stop & Quit or Quit Tray Only when running, dismisses on Escape, and quits immediately when stopped', async () => {
    const running = createMockBridge({ state: 'running' });
    render(<App bridge={running.bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Quit Aerial' }));
    expect(running.bridge.quit).not.toHaveBeenCalled();
    expect(screen.getByRole('region', { name: 'Confirm quit' })).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('region', { name: 'Confirm quit' })).toBeNull();
    expect(running.bridge.hide).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Quit Aerial' }));
    fireEvent.click(screen.getByRole('button', { name: 'Stop & Quit' }));
    await waitFor(() => {
      expect(running.bridge.stopAndQuit).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Quit Aerial' }));
    fireEvent.click(screen.getByRole('button', { name: 'Quit Tray Only' }));
    await waitFor(() => {
      expect(running.bridge.quit).toHaveBeenCalledTimes(1);
    });

    cleanup();
    useDesktopStore.getState().resetStore();

    const stopped = createMockBridge({ state: 'stopped' });
    render(<App bridge={stopped.bridge} />);
    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Stopped');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Quit Aerial' }));
    await waitFor(() => {
      expect(stopped.bridge.quit).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByRole('region', { name: 'Confirm quit' })).toBeNull();
  });

  it('renders live VM resource strip omitting zero or undefined fields', async () => {
    const { bridge } = createMockBridge({
      state: 'running',
      cpus: 4,
      memory_gib: 10,
      disk_gib: 60,
      arch: 'arm64',
    });
    render(<App bridge={bridge} />);

    const strip = await screen.findByLabelText('VM resources');
    expect(strip.textContent).toBe('4 CPUs · 10 GiB RAM · 60 GiB disk · arm64');

    cleanup();
    useDesktopStore.getState().resetStore();

    const partial = createMockBridge({
      state: 'stopped',
      cpus: 0,
      memory_gib: 8,
    });
    render(<App bridge={partial.bridge} />);

    const partialStrip = await screen.findByLabelText('VM resources');
    expect(partialStrip.textContent).toBe('8 GiB RAM');
  });

  it('shows dismissible update banner when an update is available and opens release URL', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    (bridge.checkForUpdate as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      current_version: 'v0.2.0',
      latest_version: 'desktop/v0.3.0',
      release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v0.3.0',
      update_available: true,
    });
    render(<App bridge={bridge} />);

    const banner = await screen.findByRole('status', { name: 'Update available' });
    expect(banner.textContent).toContain('desktop/v0.3.0');

    fireEvent.click(screen.getByRole('button', { name: 'Update' }));
    await waitFor(() => {
      expect(bridge.openURL).toHaveBeenCalledWith(
        'https://github.com/azylman/aerial/releases/tag/desktop/v0.3.0',
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss update' }));
    expect(screen.queryByRole('status', { name: 'Update available' })).toBeNull();
  });
});
