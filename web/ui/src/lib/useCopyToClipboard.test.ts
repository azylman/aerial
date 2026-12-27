import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cn } from './cn';
import { useCopyToClipboard } from './useCopyToClipboard';

interface Deferred<T> {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
  readonly reject: (reason?: unknown) => void;
}

function createDeferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe('cn', () => {
  it('merges conditional classes and resolves Tailwind conflicts', () => {
    const showBorder = false;
    expect(cn('px-2 py-1', showBorder && 'border', 'px-4')).toBe('py-1 px-4');
  });
});

describe('useCopyToClipboard', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('copies text successfully, tracks copied id, and resets after delay', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
      writable: true,
    });

    const { result } = renderHook(() => useCopyToClipboard<number>(2000));

    expect(result.current.copiedId).toBeNull();
    expect(result.current.copyFailedId).toBeNull();
    expect(result.current.isCopied(0)).toBe(false);

    let ok = false;
    await act(async () => {
      ok = await result.current.copy('hello world', 0);
    });

    expect(ok).toBe(true);
    expect(writeTextMock).toHaveBeenCalledWith('hello world');
    expect(result.current.copiedId).toBe(0);
    expect(result.current.isCopied(0)).toBe(true);
    expect(result.current.isCopied(1)).toBe(false);

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current.isCopied(0)).toBe(true);

    // Repeating copy restarts the reset timer.
    await act(async () => {
      await result.current.copy('hello world', 0);
    });

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current.isCopied(0)).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(result.current.copiedId).toBeNull();
    expect(result.current.isCopied(0)).toBe(false);
  });

  it('tracks failed copy attempts and resets after delay', async () => {
    const writeTextMock = vi.fn().mockRejectedValue(new Error('Permission denied'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
      writable: true,
    });

    const { result } = renderHook(() => useCopyToClipboard<string>());

    let ok = true;
    await act(async () => {
      ok = await result.current.copy('fail', 'item-a');
    });

    expect(ok).toBe(false);
    expect(result.current.copiedId).toBeNull();
    expect(result.current.copyFailedId).toBe('item-a');
    expect(result.current.isFailed('item-a')).toBe(true);
    expect(result.current.isFailed('item-b')).toBe(false);

    act(() => {
      vi.advanceTimersByTime(2500);
    });
    expect(result.current.copyFailedId).toBeNull();
    expect(result.current.isFailed('item-a')).toBe(false);
  });

  it('handles missing navigator.clipboard gracefully', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
      writable: true,
    });

    const { result } = renderHook(() => useCopyToClipboard());

    let ok = true;
    await act(async () => {
      ok = await result.current.copy('text');
    });

    expect(ok).toBe(false);
    expect(result.current.isFailed()).toBe(true);
  });

  it('resets cleanly when unmounting during an active success timer', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
      writable: true,
    });

    const { result, unmount } = renderHook(() => useCopyToClipboard(1500));

    await act(async () => {
      await result.current.copy('cmd');
    });
    expect(result.current.isCopied()).toBe(true);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('ignores stale overlapping copy completions (success and failure)', async () => {
    const first = createDeferred<void>();
    const second = createDeferred<void>();
    const writeTextMock = vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
      writable: true,
    });

    const { result } = renderHook(() => useCopyToClipboard<string>(2000));

    let p1!: Promise<boolean>;
    let p2!: Promise<boolean>;
    act(() => {
      p1 = result.current.copy('first', 'a');
      p2 = result.current.copy('second', 'b');
    });

    await act(async () => {
      second.resolve();
      expect(await p2).toBe(true);
    });
    expect(result.current.copiedId).toBe('b');

    await act(async () => {
      first.resolve();
      expect(await p1).toBe(true);
    });
    // Stale first resolution must not overwrite 'b' or leave a second timer.
    expect(result.current.copiedId).toBe('b');
    expect(vi.getTimerCount()).toBe(1);

    const third = createDeferred<void>();
    const fourth = createDeferred<void>();
    writeTextMock.mockReturnValueOnce(third.promise).mockReturnValueOnce(fourth.promise);

    let p3!: Promise<boolean>;
    let p4!: Promise<boolean>;
    act(() => {
      p3 = result.current.copy('third', 'c');
      p4 = result.current.copy('fourth', 'd');
    });

    await act(async () => {
      fourth.resolve();
      expect(await p4).toBe(true);
    });
    await act(async () => {
      third.reject(new Error('late failure'));
      expect(await p3).toBe(false);
    });
    expect(result.current.copiedId).toBe('d');
    expect(result.current.copyFailedId).toBeNull();
    expect(vi.getTimerCount()).toBe(1);
  });

  it('does not schedule a timer if unmounted while writeText is pending', async () => {
    const pending = createDeferred<void>();
    const writeTextMock = vi.fn().mockReturnValue(pending.promise);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
      writable: true,
    });

    const { result, unmount } = renderHook(() => useCopyToClipboard(2000));

    let p!: Promise<boolean>;
    act(() => {
      p = result.current.copy('cmd');
    });
    unmount();

    await act(async () => {
      pending.resolve();
      expect(await p).toBe(true);
    });
    expect(vi.getTimerCount()).toBe(0);
  });
});
