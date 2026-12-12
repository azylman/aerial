import { afterEach, describe, expect, it, vi } from 'vitest';

const { byNameMock, eventsOnMock } = vi.hoisted(() => ({
  byNameMock: vi.fn(),
  eventsOnMock: vi.fn(),
}));

vi.mock('@wailsio/runtime', () => ({
  Call: {
    ByName: byNameMock,
  },
  Events: {
    On: eventsOnMock,
  },
}));

import {
  defaultDesktopBridge,
  parseDesktopPrefs,
  parseDesktopUpdateInfo,
  parseProgressEvent,
  parseServiceSnapshot,
} from './bridge';

afterEach(() => {
  vi.clearAllMocks();
});

describe('defaultDesktopBridge', () => {
  it('invokes Wails v3 bound methods via @wailsio/runtime Call.ByName', async () => {
    byNameMock.mockResolvedValueOnce({ state: 'running', cpus: 4, memory_gib: 10, disk_gib: 30 });
    const status = await defaultDesktopBridge.getStatus();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.Status');
    expect(status).toEqual({ state: 'running', cpus: 4, memory_gib: 10, disk_gib: 30 });

    byNameMock.mockResolvedValueOnce(undefined);
    await defaultDesktopBridge.start();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.Start');

    byNameMock.mockResolvedValueOnce(['line 1', 'line 2']);
    const logs = await defaultDesktopBridge.getLogs(50);
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.GetLogs', 50);
    expect(logs).toEqual(['line 1', 'line 2']);

    byNameMock.mockResolvedValueOnce(undefined);
    await defaultDesktopBridge.hide();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.Hide');

    byNameMock.mockResolvedValueOnce({ status: { state: 'starting' }, profile: 'compact' });
    await defaultDesktopBridge.getSnapshot();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.Snapshot');

    byNameMock.mockResolvedValueOnce(true);
    const cancelled = await defaultDesktopBridge.cancelOperation();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.CancelOperation');
    expect(cancelled).toBe(true);

    byNameMock.mockResolvedValueOnce('discord://discord.com/channels/1/2');
    const discordURL = await defaultDesktopBridge.openDiscord();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.OpenDiscord');
    expect(discordURL).toBe('discord://discord.com/channels/1/2');

    byNameMock.mockResolvedValueOnce('http://127.0.0.1:30090/?token=test');
    const connectionsURL = await defaultDesktopBridge.openConnections();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.OpenConnections');
    expect(connectionsURL).toBe('http://127.0.0.1:30090/?token=test');

    byNameMock.mockResolvedValueOnce({
      current_version: 'v1.0.0',
      latest_version: 'desktop/v1.1.0',
      release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v1.1.0',
      update_available: true,
    });
    const update = await defaultDesktopBridge.checkForUpdate();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.CheckForUpdate');
    expect(update).toEqual({
      current_version: 'v1.0.0',
      latest_version: 'desktop/v1.1.0',
      release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v1.1.0',
      update_available: true,
    });
  });

  it('subscribes and unsubscribes via @wailsio/runtime Events.On', () => {
    const callbacks = new Map<string, (ev: { data?: unknown }) => void>();
    const offStatus = vi.fn();
    const offProgress = vi.fn();
    const offProfile = vi.fn();
    const offSnapshot = vi.fn();
    const offs = [offStatus, offProgress, offProfile, offSnapshot];

    eventsOnMock.mockImplementation((name: string, cb: (ev: { data?: unknown }) => void) => {
      callbacks.set(name, cb);
      return offs.shift() ?? vi.fn();
    });

    const onStatus = vi.fn();
    const onProgress = vi.fn();
    const onProfile = vi.fn();
    const onSnapshot = vi.fn();
    const unsubscribe = defaultDesktopBridge.subscribe({
      onStatus,
      onProgress,
      onProfile,
      onSnapshot,
    });

    callbacks.get('vm:status')?.({ data: { state: 'starting' } });
    callbacks.get('vm:progress')?.({ data: { stage: 'downloading', percent: 42 } });
    callbacks.get('vm:profile')?.({ data: { profile: 'compact' } });
    callbacks.get('vm:snapshot')?.({
      data: {
        status: { state: 'running' },
        profile: 'standard',
        supports_resource_profile: true,
        setup_complete: true,
        wizard: {
          discord_channel_url: 'discord://discord.com/channels/987654321098765432/123456789012345678',
          discord_web_url: 'https://discord.com/channels/987654321098765432/123456789012345678',
          discord_channel_name: 'general',
          connected_apps: ['Discord', 'GitHub'],
        },
      },
    });

    expect(onStatus).toHaveBeenCalledWith({ state: 'starting' });
    expect(onProgress).toHaveBeenCalledWith({ stage: 'downloading', percent: 42 });
    expect(onProfile).toHaveBeenCalledWith('compact');
    expect(onSnapshot).toHaveBeenCalledWith({
      status: { state: 'running' },
      profile: 'standard',
      supports_resource_profile: true,
      setup_complete: true,
      wizard: {
        discord_channel_url: 'discord://discord.com/channels/987654321098765432/123456789012345678',
        discord_web_url: 'https://discord.com/channels/987654321098765432/123456789012345678',
        discord_channel_name: 'general',
        connected_apps: ['Discord', 'GitHub'],
      },
    });

    unsubscribe();
    expect(offStatus).toHaveBeenCalledTimes(1);
    expect(offProgress).toHaveBeenCalledTimes(1);
    expect(offProfile).toHaveBeenCalledTimes(1);
    expect(offSnapshot).toHaveBeenCalledTimes(1);
  });

  it('parses determinate and indeterminate ProgressEvent fields defensively', () => {
    expect(
      parseProgressEvent({
        stage: 'downloading',
        percent: 58.4,
        indeterminate: false,
        downloaded: 584 * 1024 * 1024,
        total: 1000 * 1024 * 1024,
        bytes_per_sec: 42 * 1024 * 1024,
        part_index: 2,
        part_count: 3,
        message: 'Downloading Aerial VM image...',
        detail: 'Fetching aerial-vm-arm64.tar.zst.part02',
        started_at: 1700000000000,
      }),
    ).toEqual({
      stage: 'downloading',
      percent: 58.4,
      indeterminate: false,
      downloaded: 584 * 1024 * 1024,
      total: 1000 * 1024 * 1024,
      bytes_per_sec: 42 * 1024 * 1024,
      part_index: 2,
      part_count: 3,
      message: 'Downloading Aerial VM image...',
      detail: 'Fetching aerial-vm-arm64.tar.zst.part02',
      started_at: 1700000000000,
    });

    expect(
      parseProgressEvent({
        stage: 'booting',
        indeterminate: true,
        message: 'Booting Aerial VM...',
        detail: 'Waiting for the essential requirement 1 of 4: ssh',
        started_at: 1700000001000,
      }),
    ).toEqual({
      stage: 'booting',
      percent: 0,
      indeterminate: true,
      message: 'Booting Aerial VM...',
      detail: 'Waiting for the essential requirement 1 of 4: ssh',
      started_at: 1700000001000,
    });

    expect(parseProgressEvent({ stage: 'downloading' })).toBeNull();
  });

  it('parses ServiceSnapshot and DesktopPrefs resource_profile defensively', () => {
    expect(parseServiceSnapshot(null)).toEqual({
      status: { state: 'not_installed' },
      profile: 'standard',
      supports_resource_profile: true,
      setup_complete: false,
    });

    expect(
      parseServiceSnapshot({
        status: { state: 'running', cpus: 2, memory_gib: 8 },
        profile: 'compact',
        supports_resource_profile: false,
        setup_complete: true,
        progress: { stage: 'downloading', percent: 50 },
        active_op: 'repull',
      }),
    ).toEqual({
      status: { state: 'running', cpus: 2, memory_gib: 8 },
      profile: 'compact',
      supports_resource_profile: false,
      setup_complete: true,
      progress: { stage: 'downloading', percent: 50 },
      active_op: 'repull',
    });

    expect(
      parseServiceSnapshot({
        status: { state: 'stopped' },
        profile: 'invalid',
        progress: { stage: 'bad' },
        active_op: '',
      }),
    ).toEqual({
      status: { state: 'stopped' },
      profile: 'standard',
      supports_resource_profile: true,
      setup_complete: false,
    });

    expect(
      parseDesktopPrefs({
        launch_at_login: true,
        auto_start_vm: false,
        resource_profile: 'compact',
      }),
    ).toEqual({
      launch_at_login: true,
      auto_start_vm: false,
      resource_profile: 'compact',
    });

    expect(
      parseDesktopPrefs({
        launch_at_login: true,
        auto_start_vm: false,
        resource_profile: 'bogus',
      }),
    ).toEqual({
      launch_at_login: true,
      auto_start_vm: false,
    });
  });

  it('parses DesktopUpdateInfo defensively', () => {
    expect(parseDesktopUpdateInfo(null)).toEqual({
      current_version: 'dev',
      update_available: false,
    });

    expect(
      parseDesktopUpdateInfo({
        current_version: 'v1.0.0',
        latest_version: 'desktop/v1.2.0',
        release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0',
        update_available: true,
      }),
    ).toEqual({
      current_version: 'v1.0.0',
      latest_version: 'desktop/v1.2.0',
      release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0',
      update_available: true,
    });

    expect(
      parseDesktopUpdateInfo({
        current_version: 'v1.0.0',
        latest_version: '',
        release_url: '',
        update_available: 'yes',
      }),
    ).toEqual({
      current_version: 'v1.0.0',
      update_available: false,
    });
  });
});
