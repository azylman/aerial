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
  parseAllUpdatesStatus,
  parseBuildConcurrencySettings,
  parseClusterUpdateResult,
  parseCorePinUpdateInfo,
  parseCorePinUpdateResult,
  parseDesktopPrefs,
  parseDesktopUpdateInfo,
  parseProgressEvent,
  parseResourceLimits,
  parseResourceProfile,
  parseServiceSnapshot,
  parseVMResources,
  parseVMUpdateInfo,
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

    byNameMock.mockResolvedValueOnce(undefined);
    await defaultDesktopBridge.resizePopover?.(312.6);
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.ResizePopover', 313);

    byNameMock.mockResolvedValueOnce({ status: { state: 'starting' }, profile: 'compact' });
    await defaultDesktopBridge.getSnapshot();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.Snapshot');

    byNameMock.mockResolvedValueOnce(true);
    const cancelled = await defaultDesktopBridge.cancelOperation();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.CancelOperation');
    expect(cancelled).toBe(true);

    byNameMock.mockResolvedValueOnce(true);
    const relaunching = await defaultDesktopBridge.updateDesktopApp?.();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.UpdateDesktopApp');
    expect(relaunching).toBe(true);

    byNameMock.mockResolvedValueOnce(false);
    const noOp = await defaultDesktopBridge.updateDesktopApp?.();
    expect(noOp).toBe(false);

    byNameMock.mockResolvedValueOnce(undefined);
    await defaultDesktopBridge.clearSelfUpdateError?.();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.ClearSelfUpdateError');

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
    const offLog = vi.fn();
    const offs = [offStatus, offProgress, offProfile, offSnapshot, offLog];

    eventsOnMock.mockImplementation((name: string, cb: (ev: { data?: unknown }) => void) => {
      callbacks.set(name, cb);
      return offs.shift() ?? vi.fn();
    });

    const onStatus = vi.fn();
    const onProgress = vi.fn();
    const onProfile = vi.fn();
    const onSnapshot = vi.fn();
    const onLog = vi.fn();
    const unsubscribe = defaultDesktopBridge.subscribe({
      onStatus,
      onProgress,
      onProfile,
      onSnapshot,
      onLog,
    });

    callbacks.get('vm:status')?.({ data: { state: 'starting' } });
    callbacks.get('vm:progress')?.({ data: { stage: 'downloading', percent: 42 } });
    callbacks.get('vm:profile')?.({ data: { profile: 'compact' } });
    callbacks.get('vm:log')?.({ data: '[12:00:00] [install] Downloading image' });
    callbacks.get('vm:log')?.({ data: '' });
    callbacks.get('vm:log')?.({ data: 123 });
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
    expect(onLog).toHaveBeenCalledTimes(1);
    expect(onLog).toHaveBeenCalledWith('[12:00:00] [install] Downloading image');
    expect(onSnapshot).toHaveBeenCalledWith({
      status: { state: 'running' },
      profile: 'standard',
      supports_resource_profile: true,
      supports_keep_awake: false,
      supports_self_update: false,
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
    expect(offLog).toHaveBeenCalledTimes(1);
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
      supports_keep_awake: false,
      supports_self_update: false,
      setup_complete: false,
    });

    expect(
      parseServiceSnapshot({
        status: { state: 'running', cpus: 2, memory_gib: 8 },
        profile: 'compact',
        supports_resource_profile: false,
        supports_keep_awake: true,
        supports_self_update: true,
        last_self_update_error: '  rollback restored previous version  ',
        setup_complete: true,
        progress: { stage: 'downloading', percent: 50 },
        active_op: 'repull',
      }),
    ).toEqual({
      status: { state: 'running', cpus: 2, memory_gib: 8 },
      profile: 'compact',
      supports_resource_profile: false,
      supports_keep_awake: true,
      supports_self_update: true,
      last_self_update_error: 'rollback restored previous version',
      setup_complete: true,
      progress: { stage: 'downloading', percent: 50 },
      active_op: 'repull',
    });

    expect(
      parseServiceSnapshot({
        status: { state: 'stopped' },
        profile: 'invalid',
        supports_self_update: 'yes',
        last_self_update_error: '   ',
        progress: { stage: 'bad' },
        active_op: '',
      }),
    ).toEqual({
      status: { state: 'stopped' },
      profile: 'standard',
      supports_resource_profile: true,
      supports_keep_awake: false,
      supports_self_update: false,
      setup_complete: false,
    });

    expect(
      parseDesktopPrefs({
        launch_at_login: true,
        auto_start_vm: false,
        keep_awake_on_power: true,
        resource_profile: 'compact',
      }),
    ).toEqual({
      launch_at_login: true,
      auto_start_vm: false,
      keep_awake_on_power: true,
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
      keep_awake_on_power: false,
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

  it('parses custom profile, VM resources, resource limits, and build concurrency', async () => {
    expect(parseResourceProfile('custom')).toBe('custom');
    expect(parseResourceProfile({ profile: 'custom' })).toBe('custom');

    expect(parseVMResources({ cpus: 6, memory_gib: 12 })).toEqual({ cpus: 6, memory_gib: 12 });
    expect(parseVMResources({ cpus: 0, memory_gib: 12 })).toBeUndefined();

    const limits = {
      min_cpus: 2,
      max_cpus: 10,
      min_memory_gib: 4,
      max_memory_gib: 20,
      host_cpus: 10,
      host_memory_gib: 24,
    };
    expect(parseResourceLimits(limits)).toEqual(limits);
    expect(parseResourceLimits({ min_cpus: 2 })).toBeUndefined();

    expect(
      parseServiceSnapshot({
        status: { state: 'running' },
        profile: 'custom',
        vm_resources: { cpus: 6, memory_gib: 12 },
        resource_limits: limits,
        supports_resource_profile: true,
        setup_complete: true,
      }),
    ).toEqual({
      status: { state: 'running' },
      profile: 'custom',
      vm_resources: { cpus: 6, memory_gib: 12 },
      resource_limits: limits,
      supports_resource_profile: true,
      supports_keep_awake: false,
      supports_self_update: false,
      setup_complete: true,
    });

    expect(parseBuildConcurrencySettings(null)).toEqual({
      max_active_chunks: 1,
      configured: false,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: false,
    });

    byNameMock.mockResolvedValueOnce(undefined);
    await defaultDesktopBridge.setVMResources(6, 12);
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.SetVMResources', 6, 12);

    byNameMock.mockResolvedValueOnce({
      max_active_chunks: 3,
      configured: true,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: true,
    });
    const bc = await defaultDesktopBridge.getBuildConcurrency();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.GetBuildConcurrency');
    expect(bc.max_active_chunks).toBe(3);
    expect(bc.available).toBe(true);

    byNameMock.mockResolvedValueOnce({
      max_active_chunks: 5,
      configured: true,
      min: 1,
      max: 6,
      bootstrap_default: 1,
      available: true,
    });
    const updated = await defaultDesktopBridge.setBuildConcurrency(5);
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.SetBuildConcurrency', 5);
    expect(updated.max_active_chunks).toBe(5);
  });

  it('parses AllUpdatesStatus and ClusterUpdateResult and invokes unified update Wails methods', async () => {
    expect(parseVMUpdateInfo(null)).toEqual({
      current_version: 'dev',
      update_available: false,
    });
    expect(parseCorePinUpdateInfo(null)).toEqual({
      available: false,
      pinned: false,
      update_available: false,
    });
    expect(parseCorePinUpdateResult(null)).toEqual({
      updated: false,
      current_commit: '',
      latest_commit: '',
    });
    expect(parseAllUpdatesStatus(null)).toEqual({
      desktop: { current_version: 'dev', update_available: false },
      runtime: { current_version: 'dev', update_available: false },
      core: { available: false, pinned: false, update_available: false },
      any_cluster: false,
      any_update: false,
    });
    expect(parseClusterUpdateResult(null)).toEqual({
      runtime_updated: false,
      core_updated: false,
      core: { updated: false, current_commit: '', latest_commit: '' },
    });

    const rawAllUpdates = {
      desktop: {
        current_version: 'v0.2.0',
        latest_version: 'desktop/v0.3.0',
        release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v0.3.0',
        update_available: true,
      },
      runtime: {
        current_version: 'vm/v0.1.0',
        latest_version: 'vm/v0.2.0',
        update_available: true,
      },
      core: {
        available: true,
        pinned: true,
        current_commit: 'abc1234567890',
        latest_commit: 'def9876543210',
        next_commit: '1122334455667',
        pending_checkpoints: 2,
        update_available: true,
        changed_services: ['eri', 'synapse', ''],
      },
      any_cluster: true,
      any_update: true,
    };

    byNameMock.mockResolvedValueOnce(rawAllUpdates);
    const all = await defaultDesktopBridge.checkAllUpdates();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.CheckAllUpdates');
    expect(all).toEqual({
      desktop: {
        current_version: 'v0.2.0',
        latest_version: 'desktop/v0.3.0',
        release_url: 'https://github.com/azylman/aerial/releases/tag/desktop/v0.3.0',
        update_available: true,
      },
      runtime: {
        current_version: 'vm/v0.1.0',
        latest_version: 'vm/v0.2.0',
        update_available: true,
      },
      core: {
        available: true,
        pinned: true,
        current_commit: 'abc1234567890',
        latest_commit: 'def9876543210',
        next_commit: '1122334455667',
        pending_checkpoints: 2,
        update_available: true,
        changed_services: ['eri', 'synapse'],
      },
      any_cluster: true,
      any_update: true,
    });

    const rawClusterResult = {
      runtime_updated: true,
      core_updated: true,
      core: {
        updated: true,
        current_commit: 'abc1234567890',
        latest_commit: 'def9876543210',
        next_commit: '1122334455667',
        pending_checkpoints: 1,
        changed_services: ['eri'],
        pr: {
          number: 42,
          html_url: 'https://github.com/example/aerial-config/pull/42',
          branch: 'aerial/core-pin',
          direct_commit: false,
        },
      },
    };

    byNameMock.mockResolvedValueOnce(rawClusterResult);
    const applied = await defaultDesktopBridge.applyClusterUpdates();
    expect(byNameMock).toHaveBeenCalledWith('main.DesktopService.ApplyClusterUpdates');
    expect(applied).toEqual({
      runtime_updated: true,
      core_updated: true,
      core: {
        updated: true,
        current_commit: 'abc1234567890',
        latest_commit: 'def9876543210',
        next_commit: '1122334455667',
        pending_checkpoints: 1,
        changed_services: ['eri'],
        pr: {
          number: 42,
          html_url: 'https://github.com/example/aerial-config/pull/42',
          branch: 'aerial/core-pin',
        },
      },
    });
  });

  it('parses core pin checkpoint fields and omits zero or invalid values', () => {
    expect(
      parseCorePinUpdateInfo({
        available: true,
        pinned: true,
        current_commit: 'abc1234',
        latest_commit: 'def5678',
        next_commit: '  ',
        pending_checkpoints: 0,
        update_available: true,
      }),
    ).toEqual({
      available: true,
      pinned: true,
      current_commit: 'abc1234',
      latest_commit: 'def5678',
      update_available: true,
    });

    expect(
      parseCorePinUpdateInfo({
        available: true,
        pinned: true,
        next_commit: ' chk1234567 ',
        pending_checkpoints: 3,
        update_available: true,
      }),
    ).toEqual({
      available: true,
      pinned: true,
      next_commit: 'chk1234567',
      pending_checkpoints: 3,
      update_available: true,
    });

    expect(
      parseCorePinUpdateResult({
        updated: true,
        current_commit: 'abc1234',
        latest_commit: 'def5678',
        next_commit: '',
        pending_checkpoints: -2,
      }),
    ).toEqual({
      updated: true,
      current_commit: 'abc1234',
      latest_commit: 'def5678',
    });

    expect(
      parseCorePinUpdateResult({
        updated: true,
        current_commit: 'abc1234',
        latest_commit: 'def5678',
        next_commit: 'chk9876543',
        pending_checkpoints: 1.5,
      }),
    ).toEqual({
      updated: true,
      current_commit: 'abc1234',
      latest_commit: 'def5678',
      next_commit: 'chk9876543',
    });
  });
});
