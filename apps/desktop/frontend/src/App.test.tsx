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
