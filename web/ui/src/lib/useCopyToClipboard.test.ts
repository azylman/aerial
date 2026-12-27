import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cn } from './cn';
import { useCopyToClipboard } from './useCopyToClipboard';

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

  it('handles missing navigator.clipboard and clears pending timer on unmount', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
      writable: true,
    });

    const { result, unmount } = renderHook(() => useCopyToClipboard());

    let ok = true;
    await act(async () => {
      ok = await result.current.copy('text');
    });

    expect(ok).toBe(false);
    expect(result.current.isFailed()).toBe(true);

    unmount();
    expect(() => {
      vi.advanceTimersByTime(3000);
    }).not.toThrow();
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
});
