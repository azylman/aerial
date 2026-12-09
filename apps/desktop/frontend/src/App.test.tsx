import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import { defaultDesktopBridge, parseMemoryProfile, parseProgressEvent, parseVMStatus } from './bridge';
import { useDesktopStore } from './store/desktopStore';
import type { DesktopBridge, MemoryProfile, ProgressEvent, VMStatus } from './types';

function createMockBridge(initialStatus: VMStatus = { state: 'running' }) {
  let handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent) => void;
    onProfile: (profile: MemoryProfile) => void;
  } | null = null;

  const bridge: DesktopBridge = {
    getStatus: vi.fn(async () => initialStatus),
    start: vi.fn(async () => undefined),
    stop: vi.fn(async () => undefined),
    restart: vi.fn(async () => undefined),
    reset: vi.fn(async () => undefined),
    openSetupWizard: vi.fn(async () => 'http://127.0.0.1:30090/?token=test'),
    openConsole: vi.fn(async () => 'http://127.0.0.1:30090/console/'),
    getLogs: vi.fn(async () => ['k3s ready', 'aerial-eri healthy']),
    setMemoryProfile: vi.fn(async () => undefined),
    subscribe: vi.fn((h) => {
      handlers = h;
      return () => {
        handlers = null;
      };
    }),
  };

  return {
    bridge,
    emitProgress: (progress: ProgressEvent) => handlers?.onProgress(progress),
    emitStatus: (status: VMStatus) => handlers?.onStatus(status),
    emitProfile: (profile: MemoryProfile) => handlers?.onProfile(profile),
  };
}

afterEach(() => {
  cleanup();
  useDesktopStore.getState().resetStore();
});

describe('Aerial Desktop Tray App', () => {
  it('renders status, workspace actions, profile toggle, and lazy log drawer', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Setup Wizard' }));
    await waitFor(() => {
      expect(bridge.openSetupWizard).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Open Console' }));
    await waitFor(() => {
      expect(bridge.openConsole).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /Low-Memory/i }));
    await waitFor(() => {
      expect(bridge.setMemoryProfile).toHaveBeenCalledWith('low_memory');
    });

    fireEvent.click(screen.getByRole('button', { name: 'Show Logs' }));
    await waitFor(() => {
      expect(screen.getByText(/k3s ready/)).toBeTruthy();
    });
  });

  it('isolates Zustand progress updates so sibling ProfileToggle does not re-render', async () => {
    const { bridge, emitProgress } = createMockBridge({ state: 'starting' });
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

  it('parses bridge payloads defensively and handles default bridge', async () => {
    expect(parseVMStatus(null)).toEqual({ state: 'not_installed' });
    expect(parseVMStatus({ state: 'running', cpus: 4 })).toEqual({ state: 'running', cpus: 4 });
    expect(parseProgressEvent({ stage: 'downloading', percent: 150 })).toEqual({
      stage: 'downloading',
      percent: 100,
    });
    expect(parseProgressEvent('bad')).toBeNull();
    expect(parseMemoryProfile({ profile: 'low_memory' })).toBe('low_memory');
    expect(parseMemoryProfile('unknown')).toBeNull();

    const fallback = await defaultDesktopBridge.getStatus();
    expect(fallback.state).toBe('stopped');
    const unsub = defaultDesktopBridge.subscribe({
      onStatus: () => undefined,
      onProgress: () => undefined,
      onProfile: () => undefined,
    });
    unsub();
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
