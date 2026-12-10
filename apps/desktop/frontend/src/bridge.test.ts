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

import { defaultDesktopBridge } from './bridge';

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
  });

  it('subscribes and unsubscribes via @wailsio/runtime Events.On', () => {
    const callbacks = new Map<string, (ev: { data?: unknown }) => void>();
    const offStatus = vi.fn();
    const offProgress = vi.fn();
    const offProfile = vi.fn();
    const offs = [offStatus, offProgress, offProfile];

    eventsOnMock.mockImplementation((name: string, cb: (ev: { data?: unknown }) => void) => {
      callbacks.set(name, cb);
      return offs.shift() ?? vi.fn();
    });

    const onStatus = vi.fn();
    const onProgress = vi.fn();
    const onProfile = vi.fn();
    const unsubscribe = defaultDesktopBridge.subscribe({ onStatus, onProgress, onProfile });

    callbacks.get('vm:status')?.({ data: { state: 'starting' } });
    callbacks.get('vm:progress')?.({ data: { stage: 'downloading', percent: 42 } });
    callbacks.get('vm:profile')?.({ data: { profile: 'compact' } });

    expect(onStatus).toHaveBeenCalledWith({ state: 'starting' });
    expect(onProgress).toHaveBeenCalledWith({ stage: 'downloading', percent: 42 });
    expect(onProfile).toHaveBeenCalledWith('compact');

    unsubscribe();
    expect(offStatus).toHaveBeenCalledTimes(1);
    expect(offProgress).toHaveBeenCalledTimes(1);
    expect(offProfile).toHaveBeenCalledTimes(1);
  });
});
