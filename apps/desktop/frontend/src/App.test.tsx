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
  VMStatus,
  VersionInfo,
} from './types';

function createMockBridge(
  initialStatus: VMStatus = { state: 'running' },
  initialVersion: VersionInfo = { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' },
  initialPrefs: DesktopPrefs = { launch_at_login: false, auto_start_vm: false },
) {
  let handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent | null) => void;
    onProfile: (profile: ResourceProfile) => void;
  } | null = null;

  const bridge: DesktopBridge = {
    getStatus: vi.fn(async () => initialStatus),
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
    getPreferences: vi.fn(async () => initialPrefs),
    setPreferences: vi.fn(async (prefs: DesktopPrefs) => prefs),
    quit: vi.fn(async () => undefined),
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
});
