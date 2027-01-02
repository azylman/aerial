import { Profiler } from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App, PopoverStatusHeader } from './App';
import {
  parseDesktopPrefs,
  parseProgressEvent,
  parseResourceProfile,
  parseServiceSnapshot,
  parseVMStatus,
  parseVersionInfo,
} from './bridge';
import { ProgressBanner, formatBytes } from './components/ProgressBanner';
import { useDesktopStore } from './store/desktopStore';
import type {
  AllUpdatesStatus,
  DesktopBridge,
  DesktopPrefs,
  ProgressEvent,
  ResourceProfile,
  ServiceSnapshot,
  VMStatus,
  VersionInfo,
} from './types';

const DEFAULT_VERSION: VersionInfo = { desktop_version: 'v0.2.0', vm_version: 'v0.1.0' };
const DEFAULT_PREFS: DesktopPrefs = {
  launch_at_login: false,
  auto_start_vm: false,
  keep_awake_on_power: false,
};
const DESKTOP_RELEASE_URL = 'https://github.com/azylman/aerial/releases/tag/desktop/v0.3.0';
const DISCORD_WIZARD = {
  discord_channel_url: 'discord://discord.com/channels/987654321098765432/123456789012345678',
  discord_web_url: 'https://discord.com/channels/987654321098765432/123456789012345678',
  discord_channel_name: 'general',
  connected_apps: ['Discord', 'GitHub', 'AI Engine'],
};

function makeSnapshot(overrides: Partial<ServiceSnapshot> = {}): ServiceSnapshot {
  return {
    status: overrides.status ?? { state: 'running' },
    profile: 'standard',
    supports_resource_profile: true,
    supports_keep_awake: true,
    supports_self_update: false,
    setup_complete: true,
    ...overrides,
  };
}

function makeUpdates(overrides: {
  desktop?: Partial<AllUpdatesStatus['desktop']>;
  runtime?: Partial<AllUpdatesStatus['runtime']>;
  core?: Partial<AllUpdatesStatus['core']>;
  any_cluster?: boolean;
  any_update?: boolean;
} = {}): AllUpdatesStatus {
  const desktop = {
    current_version: 'v0.2.0',
    update_available: false,
    ...overrides.desktop,
  };
  const runtime = {
    current_version: 'v0.1.0',
    update_available: false,
    ...overrides.runtime,
  };
  const core = {
    available: true,
    pinned: true,
    current_commit: 'abc1234567890',
    latest_commit: 'abc1234567890',
    update_available: false,
    ...overrides.core,
  };
  const any_cluster = overrides.any_cluster ?? (runtime.update_available || core.update_available);
  const any_update = overrides.any_update ?? (desktop.update_available || any_cluster);
  return { desktop, runtime, core, any_cluster, any_update };
}

const selfUpdateAvailable = (release_url = DESKTOP_RELEASE_URL) =>
  makeUpdates({
    desktop: { latest_version: 'desktop/v0.3.0', release_url, update_available: true },
    core: { available: false, pinned: false, update_available: false },
  });

function createMockBridge(
  initialStatus: VMStatus = { state: 'running' },
  initialVersion: VersionInfo = DEFAULT_VERSION,
  initialPrefs: DesktopPrefs = DEFAULT_PREFS,
  initialSnapshot?: ServiceSnapshot,
) {
  let handlers: {
    onStatus: (status: VMStatus) => void;
    onProgress: (progress: ProgressEvent | null) => void;
    onProfile: (profile: ResourceProfile) => void;
    onSnapshot?: (snapshot: ServiceSnapshot) => void;
    onLog?: (line: string) => void;
  } | null = null;

  const snapshot = initialSnapshot ?? makeSnapshot({
    status: initialStatus,
    profile: initialPrefs.resource_profile ?? 'standard',
  });

  const bridge: DesktopBridge = {
    getStatus: vi.fn(async () => initialStatus),
    getSnapshot: vi.fn(async () => snapshot),
    start: vi.fn(async () => undefined),
    stop: vi.fn(async () => undefined),
    restart: vi.fn(async () => undefined),
    reset: vi.fn(async () => undefined),
    openSetupWizard: vi.fn(async () => 'http://127.0.0.1:30090/?token=test'),
    openConsole: vi.fn(async () => 'http://127.0.0.1:30080/console/'),
    openDiscord: vi.fn(async () => DISCORD_WIZARD.discord_channel_url),
    openConnections: vi.fn(async () => 'http://127.0.0.1:30090/?token=test'),
    getLogs: vi.fn(async () => ['aerial ready', 'services healthy']),
    setResourceProfile: vi.fn(async () => undefined),
    setVMResources: vi.fn(async () => undefined),
    getBuildConcurrency: vi.fn(async () => ({
      max_active_chunks: 1,
      configured: true,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: true,
    })),
    setBuildConcurrency: vi.fn(async (maxActiveChunks: number) => ({
      max_active_chunks: maxActiveChunks,
      configured: true,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: true,
    })),
    getVersionInfo: vi.fn(async () => initialVersion),
    repullVMImage: vi.fn(async () => undefined),
    cancelOperation: vi.fn(async () => true),
    getPreferences: vi.fn(async () => initialPrefs),
    setPreferences: vi.fn(async (prefs: DesktopPrefs) => prefs),
    showSettings: vi.fn(async () => undefined),
    showOnboarding: vi.fn(async () => undefined),
    hide: vi.fn(async () => undefined),
    resizePopover: vi.fn(async () => undefined),
    quit: vi.fn(async () => undefined),
    stopAndQuit: vi.fn(async () => undefined),
    checkForUpdate: vi.fn(async () => ({
      current_version: initialVersion.desktop_version,
      update_available: false,
    })),
    checkAllUpdates: vi.fn(async () =>
      makeUpdates({
        desktop: { current_version: initialVersion.desktop_version },
        runtime: { current_version: initialVersion.vm_version },
      }),
    ),
    applyClusterUpdates: vi.fn(async () => ({
      runtime_updated: false,
      core_updated: false,
      core: { updated: false, current_commit: 'abc1234567890', latest_commit: 'abc1234567890' },
    })),
    updateDesktopApp: vi.fn(async () => true),
    clearSelfUpdateError: vi.fn(async () => undefined),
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
    emitSnapshot: (snap: ServiceSnapshot) => handlers?.onSnapshot?.(snap),
    emitLog: (line: string) => handlers?.onLog?.(line),
  };
}

function expectSetupSteps(
  navName: string,
  expected: Array<{ status: 'active' | 'pending' | 'done'; text?: string }>,
) {
  const items = Array.from(screen.getByRole('navigation', { name: navName }).querySelectorAll('li'));
  expect(items).toHaveLength(expected.length);
  expected.forEach((step, idx) => {
    const el = items[idx]!;
    expect(el.getAttribute('data-status')).toBe(step.status);
    if (step.status === 'active') {
      expect(el.querySelector('[aria-current="step"]')).toBeTruthy();
    } else {
      expect(el.querySelector('[aria-current="step"]')).toBeNull();
    }
    if (step.text) {
      expect(el.textContent).toContain(step.text);
    }
  });
}

afterEach(() => {
  cleanup();
  useDesktopStore.getState().resetStore();
  window.history.replaceState({}, '', '/');
});

describe('Aerial Desktop Popover View', () => {
  it('renders Bento Dock popover with Console tile, inline Stop confirmation, Quit dialog routing, and auto-hide', async () => {
    const { bridge } = createMockBridge({ state: 'running', cpus: 4, memory_gib: 10 });
    render(<App bridge={bridge} />);

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('Running');
    });
    expect(screen.getByRole('status').textContent).not.toContain('4c / 10G');
    expect(screen.queryByRole('button', { name: /Hide/i })).toBeNull();
    expect(screen.queryByText(/Quit Tray Only/i)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Console/i }));
    await waitFor(() => {
      expect(bridge.openConsole).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(1);
    });

    // Stop requires inline 2-step confirmation with Cancel in the right slot and focused.
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    expect(bridge.stop).not.toHaveBeenCalled();
    const confirmButtonEls = Array.from(screen.getByRole('toolbar', { name: 'Service controls' }).querySelectorAll('button'));
    expect(confirmButtonEls.map((b) => b.textContent)).toEqual(['Confirm Stop', 'Cancel']);
    expect(confirmButtonEls[0]?.getAttribute('data-variant')).toBe('danger');
    expect(confirmButtonEls[1]?.hasAttribute('data-variant')).toBe(false);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));

    // Escape disarms Stop confirmation without hiding the popover; blur disarms it too.
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy();
    expect(bridge.hide).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    fireEvent(window, new Event('blur'));
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Stop' }));
    await waitFor(() => expect(bridge.stop).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
    await waitFor(() => expect(bridge.restart).toHaveBeenCalledTimes(1));

    const settingsBtn = screen.getByRole('button', { name: /Settings/i });
    expect(settingsBtn.getAttribute('aria-keyshortcuts')).toBe('Meta+, Control+,');
    fireEvent.click(settingsBtn);
    await waitFor(() => {
      expect(bridge.showSettings).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(2);
    });

    const quitBtn = screen.getByRole('button', { name: /Quit Aerial/i });
    expect(quitBtn.getAttribute('aria-keyshortcuts')).toBe('Meta+Q Control+Q');
    fireEvent.click(quitBtn);
    await waitFor(() => {
      expect(bridge.quit).toHaveBeenCalledTimes(1);
      expect(bridge.stopAndQuit).not.toHaveBeenCalled();
    });
  });

  it('hydrates busyAction from snapshot, supports cancel, and renders/dismisses update banner', async () => {
    const releaseUrl = 'https://github.com/azylman/aerial/releases/tag/v0.3.0';
    const { bridge } = createMockBridge(
      { state: 'starting' },
      DEFAULT_VERSION,
      undefined,
      makeSnapshot({
        status: { state: 'starting' },
        setup_complete: false,
        active_op: 'install',
        progress: {
          stage: 'downloading',
          percent: 40,
          downloaded: 400_000_000,
          total: 1_000_000_000,
          message: 'Downloading runtime...',
        },
      }),
    );
    bridge.checkAllUpdates = vi.fn(async () =>
      makeUpdates({
        desktop: { latest_version: 'v0.3.0', release_url: releaseUrl, update_available: true },
        core: { current_commit: 'abc1234', latest_commit: 'abc1234' },
      }),
    );

    render(<App bridge={bridge} />);
    expect(await screen.findByText(/Desktop App v0\.3\.0/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Download App' }));
    await waitFor(() => expect(bridge.openURL).toHaveBeenCalledWith(releaseUrl));

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss update' }));
    expect(screen.queryByText(/Updates available/)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(bridge.cancelOperation).toHaveBeenCalledTimes(1));
  });

  it('renders Hero Setup Bento Card for fresh install (not_installed) with step 1 active and step 2 pending', async () => {
    const { bridge } = createMockBridge(
      { state: 'not_installed' },
      undefined,
      undefined,
      makeSnapshot({ status: { state: 'not_installed' }, setup_complete: false }),
    );
    render(<App bridge={bridge} />);

    const cta = await screen.findByRole('button', { name: 'Set Up Aerial' });
    expect(screen.getByText('Downloads the local runtime once (~2–5 min)')).toBeTruthy();
    expectSetupSteps('Setup steps', [
      { status: 'active', text: 'Install Runtime' },
      { status: 'pending', text: 'Finish Setup' },
    ]);

    fireEvent.click(cta);
    await waitFor(() => expect(bridge.start).toHaveBeenCalledTimes(1));
  });

  it('renders Hero Setup Bento Card when running with setup_complete false and auto-dismisses on Open Setup Wizard', async () => {
    const status = { state: 'running' as const, cpus: 4, memory_gib: 10 };
    const { bridge } = createMockBridge(status, undefined, undefined, makeSnapshot({ status, setup_complete: false }));
    render(<App bridge={bridge} />);

    const cta = await screen.findByRole('button', { name: /Open Setup Wizard/i });
    expect(screen.getByRole('status').textContent).not.toContain('4c / 10G');
    expect(screen.getByText('Connect Discord, AI keys & persona in your browser')).toBeTruthy();
    expectSetupSteps('Setup steps', [{ status: 'done' }, { status: 'active' }]);
    expect(screen.getByRole('toolbar', { name: 'Service controls' })).toBeTruthy();

    fireEvent.click(cta);
    await waitFor(() => {
      expect(bridge.openSetupWizard).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(1);
    });
  });

  it('handles Escape, Cmd/Ctrl+, and Cmd/Ctrl+Q keyboard shortcuts in popover', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    render(<App bridge={bridge} />);
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('Running'));

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(bridge.hide).toHaveBeenCalledTimes(1));

    fireEvent.keyDown(window, { key: ',', metaKey: true });
    await waitFor(() => {
      expect(bridge.showSettings).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(2);
    });

    fireEvent.keyDown(window, { key: 'q', ctrlKey: true });
    await waitFor(() => expect(bridge.quit).toHaveBeenCalledTimes(1));
  });

  it('renders Discord bento tile, single-line Connections row, and reacts to vm:snapshot and focus', async () => {
    const { bridge, emitSnapshot } = createMockBridge(
      { state: 'running' },
      undefined,
      undefined,
      makeSnapshot({ wizard: DISCORD_WIZARD }),
    );
    render(<App bridge={bridge} />);
    expect(await screen.findByText('#general')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /Discord/i }));
    await waitFor(() => {
      expect(bridge.openDiscord).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /Connections/i }));
    await waitFor(() => {
      expect(bridge.openConnections).toHaveBeenCalledTimes(1);
      expect(bridge.hide).toHaveBeenCalledTimes(2);
    });

    act(() => emitSnapshot(makeSnapshot({ wizard: { connected_apps: ['GitHub'] } })));
    expect(screen.queryByRole('button', { name: /Discord/i })).toBeNull();
    expect(screen.getByRole('button', { name: /Connections/i })).toBeTruthy();

    fireEvent(window, new Event('focus'));
    await waitFor(() => expect(bridge.getSnapshot).toHaveBeenCalledTimes(2));
  });

  it('shows disabled styling on Console, Discord, and Connections tiles while Restart is in progress', async () => {
    let resolveRestart: (() => void) | undefined;
    const { bridge } = createMockBridge(
      { state: 'running' },
      undefined,
      undefined,
      makeSnapshot({ wizard: { ...DISCORD_WIZARD, connected_apps: ['Discord'] } }),
    );
    bridge.restart = vi.fn(() => new Promise<void>((resolve) => { resolveRestart = resolve; }));

    render(<App bridge={bridge} />);
    const consoleTile = (await screen.findByRole('button', { name: /Console/i })) as HTMLButtonElement;
    const discordTile = screen.getByRole('button', { name: /Discord/i }) as HTMLButtonElement;
    const connectionsTile = screen.getByRole('button', { name: /Connections/i }) as HTMLButtonElement;
    expect([consoleTile.disabled, discordTile.disabled, connectionsTile.disabled]).toEqual([false, false, false]);

    fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
    await waitFor(() => expect(consoleTile.disabled).toBe(true));
    for (const tile of [consoleTile, discordTile]) {
      expect(tile.disabled).toBe(true);
      expect(tile.className).toContain('data-[disabled]:pointer-events-none');
      expect(tile.className).toContain('data-[disabled]:opacity-50');
    }
    expect(connectionsTile.disabled).toBe(true);
    expect(connectionsTile.className).toContain('disabled:cursor-not-allowed');
    expect(connectionsTile.className).toContain('disabled:opacity-50');
    expect(connectionsTile.className).toContain('enabled:hover:border-accent-border');
    expect(connectionsTile.className.split(/\s+/)).not.toContain('hover:border-accent-border');

    act(() => resolveRestart?.());
    await waitFor(() => {
      expect([consoleTile.disabled, discordTile.disabled, connectionsTile.disabled]).toEqual([false, false, false]);
    });
  });

  it('reports popover content height via ResizeObserver', async () => {
    const originalResizeObserver = globalThis.ResizeObserver;
    let observedCb: ResizeObserverCallback | null = null;
    class MockResizeObserver implements ResizeObserver {
      constructor(cb: ResizeObserverCallback) { observedCb = cb; }
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    globalThis.ResizeObserver = MockResizeObserver;
    try {
      const { bridge } = createMockBridge({ state: 'running' });
      render(<App bridge={bridge} />);
      await waitFor(() => expect(screen.getByRole('status').textContent).toContain('Running'));

      act(() => {
        observedCb?.(
          [
            {
              contentRect: { height: 284.2 } as DOMRectReadOnly,
              borderBoxSize: [{ blockSize: 308.4, inlineSize: 340 }],
            } as unknown as ResizeObserverEntry,
          ],
          new MockResizeObserver(() => undefined),
        );
      });
      await waitFor(() => expect(bridge.resizePopover).toHaveBeenCalledWith(309));
    } finally {
      globalThis.ResizeObserver = originalResizeObserver;
    }
  });
});

describe('Aerial Desktop Settings View', () => {
  it('renders grouped settings, human profile labels, preferences, refresh, reset, and lazy logs', async () => {
    window.history.replaceState({}, '', '/?view=settings');
    const { bridge } = createMockBridge(
      { state: 'running', cpus: 4, memory_gib: 10 },
      { desktop_version: 'v0.3.0', vm_version: 'v0.2.0' },
      { launch_at_login: false, auto_start_vm: true, keep_awake_on_power: false },
    );
    vi.mocked(bridge.getVersionInfo)
      .mockResolvedValueOnce({ desktop_version: 'v0.3.0', vm_version: 'v0.2.0' })
      .mockResolvedValue({ desktop_version: 'v0.3.0', vm_version: 'v0.2.1' });
    render(<App bridge={bridge} />);

    expect(await screen.findByRole('heading', { name: 'Aerial Settings' }, { timeout: 3000 })).toBeTruthy();
    expect(await screen.findByText('App v0.3.0, Runtime v0.2.0, Core abc1234')).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Resource presets' })).toBeTruthy();
    for (const label of ['Casual', 'Light dev', 'Heavy']) {
      expect(screen.getByRole('button', { name: label })).toBeTruthy();
    }
    for (const hidden of [/Standard/i, /Compact/i]) {
      expect(screen.queryByRole('button', { name: hidden })).toBeNull();
    }
    expect(screen.queryByText(/GiB/)).toBeNull();
    expect(screen.queryByText(/Re-pull VM Image/i)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Casual' }));
    await waitFor(() => expect(bridge.setVMResources).toHaveBeenCalledWith(2, 8));

    const launchSwitch = screen.getByRole('switch', { name: 'Launch at Login' });
    const autoStartSwitch = screen.getByRole('switch', { name: 'Start automatically' });
    expect(launchSwitch.getAttribute('aria-checked')).toBe('false');
    expect(autoStartSwitch.getAttribute('aria-checked')).toBe('true');

    fireEvent.click(launchSwitch);
    await waitFor(() => {
      expect(bridge.setPreferences).toHaveBeenCalledWith({
        launch_at_login: true,
        auto_start_vm: true,
        keep_awake_on_power: false,
      });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Re-download' }));
    await waitFor(() => expect(bridge.repullVMImage).toHaveBeenCalledTimes(1));
    await waitFor(() => {
      expect(screen.getByText('App v0.3.0, Runtime v0.2.1, Core abc1234')).toBeTruthy();
      expect(bridge.checkAllUpdates).toHaveBeenCalledTimes(2);
    });

    fireEvent.click(screen.getByRole('button', { name: 'View Logs' }));
    await waitFor(() => expect(screen.getByText(/aerial ready/)).toBeTruthy());
    expect(screen.getByRole('toolbar', { name: 'Log actions' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Close logs' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Activity Logs' })).toBeNull());

    // AlertDialog opens, closes on Escape without resetting, and confirms destructively.
    fireEvent.click(screen.getByRole('button', { name: 'Reset…' }));
    const resetDialog = await screen.findByRole('alertdialog', { name: 'Reset Aerial?' });
    expect(resetDialog.textContent).toContain('Erase local runtime state');
    fireEvent.keyDown(resetDialog, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(bridge.reset).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Reset…' }));
    const confirmDialog = await screen.findByRole('alertdialog', { name: 'Reset Aerial?' });
    fireEvent.click(within(confirmDialog).getByRole('button', { name: 'Confirm Reset' }));
    await waitFor(() => expect(bridge.reset).toHaveBeenCalledTimes(1));
  });

  it('hides Resource Profile section when supports_resource_profile is false', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      undefined,
      undefined,
      makeSnapshot({ supports_resource_profile: false, supports_keep_awake: false }),
    );
    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByRole('heading', { name: 'Aerial Settings' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByText('Resource Profile')).toBeNull();
    expect(screen.queryByText('Configuration Repository')).toBeNull();
  });

  it('renders Configuration Repository link when present and keeps it clickable while stopped', async () => {
    const { bridge } = createMockBridge(
      { state: 'stopped' },
      undefined,
      undefined,
      makeSnapshot({ status: { state: 'stopped' }, config_repo_url: 'https://github.com/example/aerial-config' }),
    );
    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByText('Configuration Repository')).toBeTruthy();
    expect(screen.getByText('example/aerial-config')).toBeTruthy();

    const openButton = screen.getByRole('button', { name: 'Open' }) as HTMLButtonElement;
    expect(openButton.disabled).toBe(false);
    fireEvent.click(openButton);
    await waitFor(() => expect(bridge.openURL).toHaveBeenCalledWith('https://github.com/example/aerial-config'));
  });

  it('streams live vm:log lines into open LogDrawer and caps stored lines at 500', async () => {
    const { bridge, emitLog } = createMockBridge({ state: 'starting' });
    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByRole('heading', { name: 'Aerial Settings' }, { timeout: 3000 })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'View Logs' }));
    await waitFor(() => expect(screen.getByText(/aerial ready/)).toBeTruthy());

    act(() => {
      emitLog('[12:01:00] [vm] Booting VM');
      emitLog('');
    });
    expect(screen.getByText(/\[12:01:00\] \[vm\] Booting VM/)).toBeTruthy();

    act(() => {
      for (let i = 0; i < 510; i++) emitLog(`[12:02:00] [health] line-${i}`);
    });
    const logsState = useDesktopStore.getState().logsState;
    expect(logsState.kind).toBe('ready');
    if (logsState.kind === 'ready') {
      expect(logsState.lines).toHaveLength(500);
      expect(logsState.lines[0]).toBe('[12:02:00] [health] line-10');
      expect(logsState.lines[499]).toBe('[12:02:00] [health] line-509');
    }
  });
});

describe('Aerial Desktop Onboarding View', () => {
  it('renders calm first-run onboarding and transitions to Open Setup in Browser when ready', async () => {
    window.history.replaceState({}, '', '/?view=onboarding');
    const { bridge, emitProgress, emitStatus } = createMockBridge(
      { state: 'not_installed' },
      undefined,
      undefined,
      makeSnapshot({ status: { state: 'not_installed' }, setup_complete: false }),
    );
    render(<App bridge={bridge} />);

    expect(await screen.findByRole('heading', { name: 'Welcome to Aerial' })).toBeTruthy();
    expectSetupSteps('Setup checklist', [
      { status: 'active', text: 'Download & start local runtime' },
      { status: 'pending', text: 'Configure Aerial in browser' },
    ]);
    expect(screen.getByRole('button', { name: 'Get Started' })).toBeTruthy();

    act(() => {
      emitProgress({
        stage: 'downloading',
        percent: 50,
        downloaded: 1_500_000_000,
        total: 3_000_000_000,
        bytes_per_sec: 50_000_000,
        message: 'Downloading runtime...',
      });
    });
    for (const label of ['Download', 'Prepare', 'Start']) expect(screen.getByText(label)).toBeTruthy();
    expect(screen.getByText(/1\.50 GB \/ 3\.00 GB/)).toBeTruthy();
    expect(screen.queryByText(/GiB/)).toBeNull();

    act(() => {
      emitProgress(null);
      emitStatus({ state: 'running' });
    });

    const handoffBtn = await screen.findByRole('button', { name: 'Open Setup in Browser' });
    expectSetupSteps('Setup checklist', [{ status: 'done' }, { status: 'active' }]);
    expect(screen.getByText('Aerial stays accessible anytime from your menu bar.')).toBeTruthy();

    fireEvent.click(handoffBtn);
    await waitFor(() => expect(bridge.openSetupWizard).toHaveBeenCalledTimes(1));
  });
});

describe('Render Isolation & Parsers', () => {
  it('isolates PopoverStatusHeader from ProgressBanner bursts using React.Profiler', () => {
    let headerCommits = 0;
    let bannerCommits = 0;
    render(
      <div>
        <Profiler id="status-header" onRender={() => { headerCommits += 1; }}>
          <PopoverStatusHeader />
        </Profiler>
        <Profiler id="progress-banner" onRender={() => { bannerCommits += 1; }}>
          <ProgressBanner />
        </Profiler>
      </div>,
    );
    const initialHeaderCommits = headerCommits;
    const initialBannerCommits = bannerCommits;

    act(() => useDesktopStore.getState().setProgress({ stage: 'downloading', percent: 25, downloaded: 500_000_000, total: 2_000_000_000 }));
    act(() => useDesktopStore.getState().setProgress({ stage: 'downloading', percent: 75, downloaded: 1_500_000_000, total: 2_000_000_000 }));

    expect(headerCommits).toBe(initialHeaderCommits);
    expect(bannerCommits).toBeGreaterThan(initialBannerCommits);
  });

  it('parses ServiceSnapshot including setup_complete and formats bytes in GB/MB/KB', () => {
    const snap = parseServiceSnapshot({ status: { state: 'running' }, profile: 'compact', supports_resource_profile: false, setup_complete: true });
    expect(snap.setup_complete).toBe(true);
    expect(snap.profile).toBe('compact');
    expect(snap.supports_resource_profile).toBe(false);

    const fallback = parseServiceSnapshot(null);
    expect(fallback.setup_complete).toBe(false);
    expect(fallback.status.state).toBe('not_installed');

    expect(formatBytes(2_500_000_000)).toBe('2.50 GB');
    expect(formatBytes(42_500_000)).toBe('42.5 MB');
    expect(formatBytes(12_000)).toBe('12 KB');
    expect(parseVMStatus({ state: 'running', cpus: 4 }).cpus).toBe(4);
    expect(parseProgressEvent({ stage: 'booting', percent: 150 })?.percent).toBe(100);
    expect(parseResourceProfile('compact')).toBe('compact');
    expect(parseVersionInfo({ desktop_version: '1.0', vm_version: '2.0' }).vm_version).toBe('2.0');
    expect(parseDesktopPrefs({ launch_at_login: true, auto_start_vm: false }).launch_at_login).toBe(true);
  });
});

describe('Settings VM Sizing and Build Concurrency', () => {
  it('commits VM resource sliders on release, disables presets over host cap, and updates build concurrency without restart hint', async () => {
    const status = { state: 'running' as const, cpus: 4, memory_gib: 6 };
    const { bridge } = createMockBridge(
      status,
      DEFAULT_VERSION,
      { ...DEFAULT_PREFS, resource_profile: 'custom' },
      makeSnapshot({
        status,
        profile: 'custom',
        vm_resources: { cpus: 4, memory_gib: 6 },
        resource_limits: { min_cpus: 2, max_cpus: 4, min_memory_gib: 4, max_memory_gib: 6, host_cpus: 4, host_memory_gib: 8 },
      }),
    );

    render(<App bridge={bridge} view="settings" />);
    const cpuSlider = await screen.findByRole('slider', { name: 'CPU cores' });
    expect(cpuSlider.getAttribute('aria-valuetext')).toBe('4 cores');
    expect(screen.getByRole('slider', { name: 'Memory' }).getAttribute('aria-valuetext')).toBe('6 GB');
    expect(screen.getByText('Host: 4 cores, 8 GB')).toBeTruthy();

    for (const label of ['Casual', 'Light dev', 'Heavy']) {
      expect((screen.getByRole('button', { name: label }) as HTMLButtonElement).disabled).toBe(true);
    }

    fireEvent.keyDown(cpuSlider, { key: 'ArrowLeft' });
    await waitFor(() => expect(bridge.setVMResources).toHaveBeenCalledWith(3, 6));

    const concurrencySlider = await screen.findByRole('slider', { name: 'Max parallel chunks per build' });
    await waitFor(() => expect((concurrencySlider as HTMLInputElement).disabled).toBe(false));
    expect(concurrencySlider.getAttribute('aria-valuetext')).toBe('1 chunk');
    expect(screen.getByText('Applies within ~1 min (no restart needed).')).toBeTruthy();

    fireEvent.keyDown(concurrencySlider, { key: 'ArrowRight' });
    await waitFor(() => expect(bridge.setBuildConcurrency).toHaveBeenCalledWith(2));
  });

  it('snaps both sliders on Light dev / Heavy quick-jump click and marks active tier pressed', async () => {
    const status = { state: 'running' as const, cpus: 4, memory_gib: 12 };
    const { bridge } = createMockBridge(
      status,
      DEFAULT_VERSION,
      undefined,
      makeSnapshot({
        status,
        profile: 'custom',
        vm_resources: { cpus: 4, memory_gib: 12 },
        resource_limits: { min_cpus: 2, max_cpus: 12, min_memory_gib: 4, max_memory_gib: 32, host_cpus: 14, host_memory_gib: 64 },
      }),
    );

    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByText('Host: 14 cores, 64 GB')).toBeTruthy();
    expect(screen.getByText('Click a tier to snap both, or drag either bar.')).toBeTruthy();

    const casualBtn = screen.getByRole('button', { name: 'Casual' }) as HTMLButtonElement;
    const lightDevBtn = screen.getByRole('button', { name: 'Light dev' }) as HTMLButtonElement;
    const heavyBtn = screen.getByRole('button', { name: 'Heavy' }) as HTMLButtonElement;
    expect([casualBtn.disabled, lightDevBtn.disabled, heavyBtn.disabled]).toEqual([false, false, false]);
    expect(lightDevBtn.getAttribute('aria-pressed')).toBe('true');
    expect(heavyBtn.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(heavyBtn);
    await waitFor(() => expect(bridge.setVMResources).toHaveBeenCalledWith(8, 24));
    expect(heavyBtn.getAttribute('aria-pressed')).toBe('true');
    expect(lightDevBtn.getAttribute('aria-pressed')).toBe('false');
  });

  it('disables build concurrency slider when unavailable', async () => {
    const { bridge } = createMockBridge({ state: 'stopped' });
    bridge.getBuildConcurrency = vi.fn(async () => ({
      max_active_chunks: 1, configured: false, min: 1, max: 6, bootstrap_default: 1, available: false,
    }));

    render(<App bridge={bridge} view="settings" />);
    const concurrencySlider = await screen.findByRole('slider', { name: 'Max parallel chunks per build' });
    await waitFor(() => expect((concurrencySlider as HTMLInputElement).disabled).toBe(true));
    expect(screen.getByText('Start Aerial and complete setup to configure build concurrency.')).toBeTruthy();
  });

  it('renders Keep Aerial awake on power toggle when supported and updates preferences', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      DEFAULT_VERSION,
      { launch_at_login: false, auto_start_vm: true, keep_awake_on_power: false },
      makeSnapshot({ supports_keep_awake: true }),
    );
    render(<App bridge={bridge} view="settings" />);

    const toggle = await screen.findByRole('switch', { name: 'Keep Aerial awake on power' });
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(toggle);
    await waitFor(() => {
      expect(bridge.setPreferences).toHaveBeenCalledWith({
        launch_at_login: false,
        auto_start_vm: true,
        keep_awake_on_power: true,
      });
    });
  });

  it('hides Keep Aerial awake on power toggle when unsupported', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      DEFAULT_VERSION,
      DEFAULT_PREFS,
      makeSnapshot({ supports_resource_profile: false, supports_keep_awake: false }),
    );
    render(<App bridge={bridge} view="settings" />);
    await screen.findByRole('switch', { name: 'Start automatically' });
    expect(screen.queryByRole('switch', { name: 'Keep Aerial awake on power' })).toBeNull();
  });
});

describe('Unified Updates UI', () => {
  it('renders core-only banner and applies cluster update + re-checks status on click', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    const checkAllUpdatesMock = vi
      .fn()
      .mockResolvedValueOnce(makeUpdates({
        core: { current_commit: '1111111aaaaaaa', latest_commit: '2222222bbbbbbb', update_available: true, changed_services: ['eri', 'synapse'] },
      }))
      .mockResolvedValueOnce(makeUpdates({ core: { current_commit: '2222222bbbbbbb', latest_commit: '2222222bbbbbbb' } }));
    bridge.checkAllUpdates = checkAllUpdatesMock;
    bridge.applyClusterUpdates = vi.fn(async () => ({
      runtime_updated: false,
      core_updated: true,
      core: { updated: true, current_commit: '1111111aaaaaaa', latest_commit: '2222222bbbbbbb', changed_services: ['eri', 'synapse'] },
    }));

    render(<App bridge={bridge} />);
    expect(await screen.findByText('Aerial Core (2 services + skills)')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download App' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Update' }));
    await waitFor(() => {
      expect(bridge.applyClusterUpdates).toHaveBeenCalledTimes(1);
      expect(checkAllUpdatesMock).toHaveBeenCalledTimes(2);
    });
    expect(screen.queryByText('Updates available')).toBeNull();
  });

  it.each([
    [
      'runtime+core banner with single Update button and no Download App button',
      makeUpdates({
        runtime: { current_version: 'vm/v0.1.0', latest_version: 'vm/v0.2.0', update_available: true },
        core: { current_commit: '1111111', latest_commit: '2222222', update_available: true, changed_services: ['haro'] },
      }),
      'VM Runtime vm/v0.2.0, Aerial Core (1 service + skills)',
      false,
    ],
    [
      'all-three banner with both Update and Download App buttons',
      makeUpdates({
        desktop: { latest_version: 'desktop/v0.3.0', release_url: DESKTOP_RELEASE_URL, update_available: true },
        runtime: { current_version: 'vm/v0.1.0', latest_version: 'vm/v0.2.0', update_available: true },
        core: { current_commit: '1111111', latest_commit: '2222222', update_available: true, changed_services: ['eri', 'haro', 'vanadis'] },
      }),
      'Desktop App desktop/v0.3.0, VM Runtime vm/v0.2.0, Aerial Core (3 services + skills)',
      true,
    ],
  ])('renders %s', async (_label, updates, expectedText, showDownload) => {
    const { bridge } = createMockBridge({ state: 'running' });
    bridge.checkAllUpdates = vi.fn(async () => updates);
    render(<App bridge={bridge} />);
    expect(await screen.findByText(expectedText)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Update' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download App' }) !== null).toBe(showDownload);
  });

  it('renders SettingsView up-to-date state with pinned Core short SHA and Check button', async () => {
    const { bridge } = createMockBridge({ state: 'running' }, { desktop_version: 'v0.3.0', vm_version: 'vm/v0.2.0' });
    vi.mocked(bridge.getVersionInfo)
      .mockResolvedValueOnce({ desktop_version: 'v0.3.0', vm_version: 'vm/v0.2.0' })
      .mockResolvedValue({ desktop_version: 'v0.3.0', vm_version: 'vm/v0.2.1' });

    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByText('App v0.3.0, Runtime vm/v0.2.0, Core abc1234')).toBeTruthy();
    expect(screen.getByText('Up to date')).toBeTruthy();
    expect(screen.getByText('Re-download VM Runtime')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Download App' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => {
      expect(bridge.checkAllUpdates).toHaveBeenCalledTimes(2);
      expect(screen.getByText('App v0.3.0, Runtime vm/v0.2.1, Core abc1234')).toBeTruthy();
    });
  });

  it('renders SettingsView updates-available checklist and triggers Update and Download App', async () => {
    const { bridge } = createMockBridge({ state: 'running' }, { desktop_version: 'v0.2.0', vm_version: 'vm/v0.1.0' });
    bridge.checkAllUpdates = vi.fn(async () =>
      makeUpdates({
        desktop: { latest_version: 'desktop/v0.3.0', release_url: DESKTOP_RELEASE_URL, update_available: true },
        runtime: { current_version: 'vm/v0.1.0', latest_version: 'vm/v0.2.0', update_available: true },
        core: { latest_commit: 'def9876543210', update_available: true, changed_services: ['eri', 'synapse'] },
      }),
    );

    render(<App bridge={bridge} view="settings" />);
    const checklist = await screen.findByRole('list', { name: 'Available updates' });
    for (const text of ['Desktop App desktop/v0.3.0', 'VM Runtime vm/v0.2.0', 'Aerial Core (2 services + skills — def9876)']) {
      expect(checklist.textContent).toContain(text);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Download App' }));
    await waitFor(() => expect(bridge.openURL).toHaveBeenCalledWith(DESKTOP_RELEASE_URL));
    fireEvent.click(screen.getByRole('button', { name: 'Update' }));
    await waitFor(() => expect(bridge.applyClusterUpdates).toHaveBeenCalledTimes(1));
  });

  it.each([
    [
      'with next_commit and rerun note',
      { next_commit: '1122334455667', pending_checkpoints: 2, changed_services: ['eri', 'synapse'] },
      'Aerial Core — Step 1 of 3 (migration checkpoint 1122334)',
      true,
    ],
    [
      'gracefully when next_commit is empty',
      { pending_checkpoints: 1 },
      'Aerial Core — Step 1 of 2 (migration checkpoint)',
      false,
    ],
  ])('renders SettingsView Aerial Core checkpoint step %s', async (_label, corePatch, expectedText, expectRerunNote) => {
    const { bridge } = createMockBridge({ state: 'running' }, { desktop_version: 'v0.3.0', vm_version: 'vm/v0.2.0' });
    bridge.checkAllUpdates = vi.fn(async () =>
      makeUpdates({
        desktop: { current_version: 'v0.3.0', latest_version: 'desktop/v0.3.0' },
        runtime: { current_version: 'vm/v0.2.0', latest_version: 'vm/v0.2.0' },
        core: { latest_commit: 'def9876543210', update_available: true, ...corePatch },
      }),
    );

    render(<App bridge={bridge} view="settings" />);
    const checklist = await screen.findByRole('list', { name: 'Available updates' });
    expect(checklist.textContent).toContain(expectedText);
    if (expectRerunNote) {
      expect(screen.getByText('Run Update again once this rollout finishes to continue to the next step.')).toBeTruthy();
    }
  });

  it('renders Update & Relaunch when supports_self_update is true and does not call trailing getStatus', async () => {
    const { bridge } = createMockBridge({ state: 'running' }, DEFAULT_VERSION, undefined, makeSnapshot({ supports_self_update: true }));
    bridge.checkAllUpdates = vi.fn(async () => selfUpdateAvailable());

    let resolveUpdate: ((relaunching: boolean) => void) | undefined;
    bridge.updateDesktopApp = vi.fn(() => new Promise<boolean>((resolve) => { resolveUpdate = resolve; }));

    render(<App bridge={bridge} />);
    const updateBtn = (await screen.findByRole('button', { name: 'Update & Relaunch' })) as HTMLButtonElement;
    expect(screen.queryByRole('button', { name: 'Download App' })).toBeNull();
    const getStatusCallsBefore = (bridge.getStatus as ReturnType<typeof vi.fn>).mock.calls.length;

    fireEvent.click(updateBtn);
    await waitFor(() => expect(bridge.updateDesktopApp).toHaveBeenCalledTimes(1));
    expect((screen.getByRole('button', { name: 'Updating…' }) as HTMLButtonElement).disabled).toBe(true);

    await act(async () => { resolveUpdate?.(true); });
    expect((bridge.getStatus as ReturnType<typeof vi.fn>).mock.calls.length).toBe(getStatusCallsBefore);
    expect((screen.getByRole('button', { name: 'Updating…' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('clears busy state and refreshes update status when updateDesktopApp returns false (no update available)', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      { desktop_version: 'v0.3.0', vm_version: 'v0.1.0' },
      undefined,
      makeSnapshot({ supports_self_update: true, last_self_update_error: 'Stale rollback error' }),
    );
    const checkAllUpdatesMock = vi
      .fn()
      .mockResolvedValueOnce(selfUpdateAvailable())
      .mockResolvedValueOnce(makeUpdates({ desktop: { current_version: 'v0.3.0', latest_version: 'desktop/v0.3.0' }, core: { available: false, pinned: false } }));
    bridge.checkAllUpdates = checkAllUpdatesMock;
    bridge.updateDesktopApp = vi.fn(async () => false);

    render(<App bridge={bridge} />);
    const alert = await screen.findByRole('alert');
    const getStatusCallsBefore = (bridge.getStatus as ReturnType<typeof vi.fn>).mock.calls.length;

    fireEvent.click(within(alert).getByRole('button', { name: 'Retry Update' }));
    await waitFor(() => {
      expect(bridge.updateDesktopApp).toHaveBeenCalledTimes(1);
      expect(checkAllUpdatesMock).toHaveBeenCalledTimes(2);
    });
    expect(useDesktopStore.getState().busyAction).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('Updates available')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Updating…' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Restart' }) as HTMLButtonElement).disabled).toBe(false);
    expect((bridge.getStatus as ReturnType<typeof vi.fn>).mock.calls.length).toBe(getStatusCallsBefore);
  });

  it('surfaces pre-quit self-update failure with Retry Update primary and Download manually secondary', async () => {
    const { bridge, emitProgress } = createMockBridge({ state: 'running' }, DEFAULT_VERSION, undefined, makeSnapshot({ supports_self_update: true }));
    bridge.checkAllUpdates = vi.fn(async () => selfUpdateAvailable());
    bridge.updateDesktopApp = vi
      .fn()
      .mockImplementationOnce(async () => {
        emitProgress({ stage: 'app_downloading', percent: 35, indeterminate: true, non_cancellable: true, message: 'Downloading Aerial update...' });
        throw new Error('Checksum verification failed');
      })
      .mockResolvedValueOnce(true);

    render(<App bridge={bridge} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Update & Relaunch' }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Checksum verification failed');
    expect(useDesktopStore.getState().errorMessage).toBeNull();
    expect(useDesktopStore.getState().busyAction).toBeNull();
    expect(useDesktopStore.getState().progress).toBeNull();

    fireEvent.click(within(alert).getByRole('button', { name: 'Download manually' }));
    await waitFor(() => expect(bridge.openURL).toHaveBeenCalledWith(DESKTOP_RELEASE_URL));

    fireEvent.click(within(alert).getByRole('button', { name: 'Retry Update' }));
    await waitFor(() => expect(bridge.updateDesktopApp).toHaveBeenCalledTimes(2));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('surfaces post-rollback last_self_update_error on relaunch in popover and SettingsView', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      DEFAULT_VERSION,
      undefined,
      makeSnapshot({ supports_self_update: true, last_self_update_error: 'Update rolled back after swap failed' }),
    );
    bridge.checkAllUpdates = vi.fn(async () => selfUpdateAvailable());

    const { unmount } = render(<App bridge={bridge} />);
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Update rolled back after swap failed');
    expect(within(alert).getByRole('button', { name: 'Retry Update' })).toBeTruthy();
    expect(within(alert).getByRole('button', { name: 'Download manually' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download App' })).toBeNull();

    unmount();
    render(<App bridge={bridge} view="settings" />);
    const settingsAlert = await screen.findByRole('alert');
    expect(settingsAlert.textContent).toContain('Update rolled back after swap failed');
    expect(screen.queryByRole('button', { name: 'Download App' })).toBeNull();

    fireEvent.click(within(settingsAlert).getByRole('button', { name: 'Retry Update' }));
    await waitFor(() => expect(bridge.updateDesktopApp).toHaveBeenCalledTimes(1));
    expect(useDesktopStore.getState().lastSelfUpdateError).toBeNull();
  });

  it('clears persisted post-rollback error on dismiss so focus snapshot hydration does not restore it', async () => {
    let persistedError: string | undefined = 'Update rolled back after swap failed';
    const { bridge } = createMockBridge({ state: 'running' });
    bridge.getSnapshot = vi.fn(async (): Promise<ServiceSnapshot> =>
      makeSnapshot({ supports_self_update: true, ...(persistedError ? { last_self_update_error: persistedError } : {}) }),
    );
    bridge.clearSelfUpdateError = vi.fn(async () => { persistedError = undefined; });

    render(<App bridge={bridge} />);
    expect(await screen.findByRole('alert')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss update error' }));
    await waitFor(() => expect(bridge.clearSelfUpdateError).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('alert')).toBeNull();

    fireEvent(window, new Event('focus'));
    await waitFor(() => expect(bridge.getSnapshot).toHaveBeenCalledTimes(2));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('never shows Download manually or Retry Update on unrelated error banners', async () => {
    const { bridge } = createMockBridge({ state: 'running' }, DEFAULT_VERSION, undefined, makeSnapshot({ supports_self_update: true }));
    bridge.checkAllUpdates = vi.fn(async () => selfUpdateAvailable());

    render(<App bridge={bridge} />);
    await screen.findByRole('button', { name: 'Update & Relaunch' });

    act(() => useDesktopStore.getState().setErrorMessage('Failed to update VM resources'));
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('Failed to update VM resources');
    expect(within(alert).queryByRole('button', { name: 'Download manually' })).toBeNull();
    expect(within(alert).queryByRole('button', { name: 'Retry Update' })).toBeNull();
  });

  it('supports arrow-key roving tabIndex on Quick actions and Service controls toolbars', async () => {
    const { bridge } = createMockBridge(
      { state: 'running' },
      undefined,
      undefined,
      makeSnapshot({ wizard: { discord_channel_url: DISCORD_WIZARD.discord_channel_url, discord_channel_name: 'general' } }),
    );
    render(<App bridge={bridge} />);

    const [consoleBtn, discordBtn] = within(await screen.findByRole('toolbar', { name: 'Quick actions' })).getAllByRole('button');
    if (!consoleBtn || !discordBtn) throw new Error('Expected Console and Discord toolbar buttons');
    expect(consoleBtn.getAttribute('tabindex')).toBe('0');
    expect(discordBtn.getAttribute('tabindex')).toBe('-1');

    consoleBtn.focus();
    fireEvent.keyDown(consoleBtn, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(discordBtn));
    expect(discordBtn.getAttribute('tabindex')).toBe('0');
    expect(consoleBtn.getAttribute('tabindex')).toBe('-1');

    const [restartBtn, stopBtn] = within(screen.getByRole('toolbar', { name: 'Service controls' })).getAllByRole('button');
    if (!restartBtn || !stopBtn) throw new Error('Expected Restart and Stop toolbar buttons');
    expect(restartBtn.getAttribute('tabindex')).toBe('0');
    expect(stopBtn.getAttribute('tabindex')).toBe('-1');

    restartBtn.focus();
    fireEvent.keyDown(restartBtn, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(stopBtn));
  });

  it('hides the 3-step VM startup stepper in ProgressBanner for self-update stages', () => {
    for (const stage of ['app_downloading', 'app_verifying', 'app_staging']) {
      act(() => {
        useDesktopStore.getState().setProgress({ stage, percent: 50, indeterminate: true, non_cancellable: true, message: `Stage ${stage}` });
      });
      const { unmount } = render(<ProgressBanner />);
      const bar = screen.getByRole('progressbar', { name: `Stage ${stage}` });
      expect(bar.hasAttribute('data-indeterminate')).toBe(true);
      expect(bar.getAttribute('aria-valuenow')).toBeNull();
      expect(bar.getAttribute('aria-valuetext')).toBe(`Stage ${stage}`);
      expect(screen.queryByRole('list', { name: 'Startup steps' })).toBeNull();
      unmount();
    }
  });

  it('exposes accessible switch descriptions, drawer trigger state, slider descriptions, and touch targets in SettingsView', async () => {
    const { bridge } = createMockBridge({ state: 'running' });
    render(<App bridge={bridge} view="settings" />);
    expect(await screen.findByRole('heading', { name: 'Aerial Settings' }, { timeout: 3000 })).toBeTruthy();

    for (const name of ['Launch at Login', 'Start automatically', 'Keep Aerial awake on power']) {
      const sw = screen.getByRole('switch', { name });
      const descId = sw.getAttribute('aria-describedby');
      expect(descId).toBeTruthy();
      expect(descId ? document.getElementById(descId)?.textContent : '').toBeTruthy();
      expect(sw.getAttribute('data-touch-target')).toBe('true');
    }

    expect(screen.getByRole('group', { name: 'Resource presets' }).getAttribute('data-touch-target')).toBe('true');
    const concurrencyThumb = screen.getByRole('slider', { name: 'Max parallel chunks per build' });
    expect(concurrencyThumb.getAttribute('aria-describedby')).toBe('build-concurrency-desc');
    expect(document.getElementById('build-concurrency-desc')?.textContent).toBeTruthy();

    const logsBtn = screen.getByRole('button', { name: 'View Logs' });
    expect(logsBtn.getAttribute('aria-expanded')).toBe('false');
    expect(logsBtn.getAttribute('aria-haspopup')).toBe('dialog');
    fireEvent.click(logsBtn);
    expect(await screen.findByRole('dialog', { name: 'Activity Logs' })).toBeTruthy();
    expect(useDesktopStore.getState().logsOpen).toBe(true);
  });

  it('uses min-h-dvh in OnboardingView and makes ProgressBanner detail tooltip keyboard-focusable', async () => {
    const { bridge } = createMockBridge({ state: 'not_installed' });
    const { unmount } = render(<App bridge={bridge} view="onboarding" />);
    await screen.findByRole('heading', { name: 'Welcome to Aerial' });
    const main = document.querySelector('main');
    expect(main?.className).toContain('min-h-dvh');
    expect(main?.className).not.toContain('min-h-screen');
    unmount();

    act(() => {
      useDesktopStore.getState().setProgress({
        stage: 'downloading',
        percent: 42,
        downloaded: 420,
        total: 1000,
        message: 'Downloading runtime…',
        detail: 'Fetching container archive from mirror',
      });
    });
    render(<ProgressBanner onCancel={vi.fn()} />);
    expect(screen.getByText('Fetching container archive from mirror').closest('[tabindex="0"]')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Cancel' }).getAttribute('data-touch-target')).toBe('true');
  });
});
