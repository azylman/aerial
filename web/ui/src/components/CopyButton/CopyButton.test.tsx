import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CopyButton } from './CopyButton';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  cleanup();
});

describe('CopyButton', () => {
  it('renders icon-only by default, copies text, shows copied state, and resets', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onCopy = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    render(<CopyButton value="npm test" resetDelay={1500} onCopy={onCopy} className="copy-el" />);
    const button = screen.getByRole('button', { name: 'Copy to clipboard' });
    const liveRegion = screen.getByRole('status');
    expect(liveRegion.getAttribute('aria-live')).toBe('polite');
    expect(liveRegion.className).toContain('sr-only');
    expect(liveRegion.textContent).toBe('');
    expect(button.getAttribute('data-variant')).toBe('ghost');
    expect(button.getAttribute('data-size')).toBe('sm');
    expect(button.className).toContain('copy-el');

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });

    expect(writeText).toHaveBeenCalledWith('npm test');
    expect(onCopy).toHaveBeenCalledWith(true);
    expect(button.getAttribute('aria-label')).toBe('Copied');
    expect(liveRegion.textContent).toBe('Copied');
    expect(button.getAttribute('data-copied')).toBe('true');
    expect(button.className).toContain('text-ok');
    expect(button.className).toContain('hover:text-ok');
    expect(button.className).not.toContain('hover:text-ink');

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(button.getAttribute('aria-label')).toBe('Copy to clipboard');
    expect(liveRegion.textContent).toBe('');
    expect(button.getAttribute('data-copied')).toBeNull();
    expect(button.className).toContain('hover:text-ink');
  });

  it('renders labeled button variant and shows copiedLabel / failedLabel', async () => {
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('denied'));
    const onCopy = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    render(
      <CopyButton
        value="kubectl get pods"
        label="Copy command"
        copiedLabel="Done!"
        failedLabel="Oops"
        resetDelay={1000}
        onCopy={onCopy}
      />,
    );

    const button = screen.getByRole('button', { name: 'Copy command' });
    expect(button.getAttribute('data-variant')).toBe('ghost');
    expect(button.getAttribute('data-size')).toBe('sm');

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(button.textContent).toBe('Done!');
    expect(onCopy).toHaveBeenLastCalledWith(true);

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(button.textContent).toBe('Copy command');

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(button.textContent).toBe('Oops');
    expect(screen.getByRole('status').textContent).toBe('Oops');
    expect(button.getAttribute('data-failed')).toBe('true');
    expect(onCopy).toHaveBeenLastCalledWith(false);
  });

  it('forwards optional touchTarget prop to Button in both icon-only and labeled modes', () => {
    render(
      <>
        <CopyButton value="one" touchTarget aria-label="Copy one" />
        <CopyButton value="two" label="Copy two" touchTarget />
        <CopyButton value="three" aria-label="Copy three" />
      </>,
    );

    expect(screen.getByRole('button', { name: 'Copy one' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Copy two' }).getAttribute('data-touch-target')).toBe('true');
    expect(screen.getByRole('button', { name: 'Copy three' }).getAttribute('data-touch-target')).toBeNull();
  });

  it('shows failed state for icon-only button and respects defaultPrevented', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('blocked'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    const { rerender } = render(
      <CopyButton
        value="secret"
        aria-label="Copy token"
        onClick={(event) => {
          event.preventDefault();
        }}
      />,
    );

    const button = screen.getByRole('button', { name: 'Copy token' });
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).not.toHaveBeenCalled();

    rerender(<CopyButton value="secret" aria-label="Copy token" />);
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('secret');
    expect(button.getAttribute('aria-label')).toBe('Copy failed');
    expect(button.getAttribute('data-failed')).toBe('true');
    expect(button.className).toContain('text-danger');
    expect(button.className).toContain('hover:text-danger');
    expect(button.className).not.toContain('hover:text-ink');
  });

  it('updates and restores caller aria-label in labeled mode', async () => {
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('denied'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    render(
      <CopyButton
        value="tok_123"
        label="Copy"
        aria-label="Copy token"
        copiedLabel="Copied token"
        failedLabel="Token copy failed"
        resetDelay={1000}
      />,
    );

    const button = screen.getByRole('button', { name: 'Copy token' });

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(button.getAttribute('aria-label')).toBe('Copied token');

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(button.getAttribute('aria-label')).toBe('Copy token');

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(button.getAttribute('aria-label')).toBe('Token copy failed');
  });

  it('uses failedAriaLabel when provided to preserve descriptive names on failure', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('denied'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    render(
      <CopyButton
        value="prompt"
        label="COPY"
        aria-label="Copy prompt text"
        failedLabel="COPY"
        failedAriaLabel="Copy prompt text"
      />,
    );

    const button = screen.getByRole('button', { name: 'Copy prompt text' });
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(button.textContent).toBe('COPY');
    expect(button.getAttribute('aria-label')).toBe('Copy prompt text');
    expect(button.getAttribute('data-failed')).toBe('true');
  });

  it('supports lazy sync and async value getters and handles empty/rejected values', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onCopy = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    const { rerender } = render(
      <CopyButton value={() => 'sync value'} onCopy={onCopy} resetDelay={1000} />,
    );
    const button = screen.getByRole('button', { name: 'Copy to clipboard' });

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('sync value');
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onCopy).toHaveBeenLastCalledWith(true);

    onCopy.mockClear();
    rerender(
      <CopyButton
        value={async () => 'async value'}
        onCopy={onCopy}
        resetDelay={1000}
      />,
    );
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('async value');
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onCopy).toHaveBeenLastCalledWith(true);

    writeText.mockClear();
    onCopy.mockClear();
    rerender(
      <CopyButton value={async () => ''} onCopy={onCopy} resetDelay={1000} />,
    );
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).not.toHaveBeenCalled();
    expect(button.getAttribute('data-failed')).toBe('true');
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onCopy).toHaveBeenLastCalledWith(false);

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(button.getAttribute('data-failed')).toBeNull();
    onCopy.mockClear();
    rerender(
      <CopyButton
        value={async () => {
          throw new Error('fetch failed');
        }}
        onCopy={onCopy}
        resetDelay={1000}
      />,
    );
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });
    expect(writeText).not.toHaveBeenCalled();
    expect(button.getAttribute('data-failed')).toBe('true');
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onCopy).toHaveBeenLastCalledWith(false);
  });

  it('ignores stale deferred getter results after a newer copy', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    let resolveFirst!: (value: string) => void;
    const firstPromise = new Promise<string>((resolve) => {
      resolveFirst = resolve;
    });

    const { rerender } = render(<CopyButton value={() => firstPromise} />);
    const button = screen.getByRole('button', { name: 'Copy to clipboard' });

    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });

    rerender(<CopyButton value="second value" />);
    await act(async () => {
      fireEvent.click(button);
      await Promise.resolve();
    });

    await act(async () => {
      resolveFirst('stale first value');
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledWith('second value');
  });

  it('uses ClipboardItem with navigator.clipboard.write for function values when available', async () => {
    const readBlobText = (blob: Blob) =>
      typeof blob.text === 'function'
        ? blob.text()
        : new Promise<string>((resolve, reject) => {
            const reader = new FileReader();
            reader.onload = () => resolve(String(reader.result));
            reader.onerror = () => reject(reader.error);
            reader.readAsText(blob);
          });

    const write = vi.fn().mockImplementation(async (items: MockClipboardItem[]) => {
      const blob = await items[0]?.items['text/plain'];
      if (!blob) {
        throw new Error('Missing text/plain entry');
      }
      return blob;
    });
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onCopy = vi.fn();
    const origClipboardItem = globalThis.ClipboardItem;
    class MockClipboardItem {
      constructor(public readonly items: Record<string, Blob | Promise<Blob>>) {}
    }
    Object.defineProperty(globalThis, 'ClipboardItem', {
      value: MockClipboardItem,
      configurable: true,
      writable: true,
    });
    Object.defineProperty(navigator, 'clipboard', {
      value: { write, writeText },
      configurable: true,
      writable: true,
    });

    try {
      const { rerender } = render(
        <CopyButton value={async () => 'safari safe'} onCopy={onCopy} resetDelay={1000} />,
      );
      const button = screen.getByRole('button', { name: 'Copy to clipboard' });

      await act(async () => {
        fireEvent.click(button);
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(write).toHaveBeenCalledTimes(1);
      expect(writeText).not.toHaveBeenCalled();
      const successBlob = (await write.mock.results[0]?.value) as Blob;
      expect(successBlob.type).toBe('text/plain');
      expect(await readBlobText(successBlob)).toBe('safari safe');
      expect(onCopy).toHaveBeenCalledTimes(1);
      expect(onCopy).toHaveBeenLastCalledWith(true);

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      onCopy.mockClear();
      write.mockClear();
      rerender(<CopyButton value={async () => ''} onCopy={onCopy} resetDelay={1000} />);
      await act(async () => {
        fireEvent.click(button);
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(button.getAttribute('data-failed')).toBe('true');
      expect(onCopy).toHaveBeenCalledTimes(1);
      expect(onCopy).toHaveBeenLastCalledWith(false);

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      onCopy.mockClear();
      write.mockClear();
      rerender(
        <CopyButton
          value={async () => {
            throw new Error('boom');
          }}
          onCopy={onCopy}
          resetDelay={1000}
        />,
      );
      await act(async () => {
        fireEvent.click(button);
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(button.getAttribute('data-failed')).toBe('true');
      expect(onCopy).toHaveBeenCalledTimes(1);
      expect(onCopy).toHaveBeenLastCalledWith(false);

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      onCopy.mockClear();
      write.mockClear();
      let resolveFirst!: (value: string) => void;
      const firstPromise = new Promise<string>((resolve) => {
        resolveFirst = resolve;
      });
      rerender(<CopyButton value={() => firstPromise} onCopy={onCopy} resetDelay={1000} />);
      await act(async () => {
        fireEvent.click(button);
        await Promise.resolve();
      });

      rerender(<CopyButton value="newer value" onCopy={onCopy} resetDelay={1000} />);
      await act(async () => {
        fireEvent.click(button);
        await Promise.resolve();
      });

      await act(async () => {
        resolveFirst('stale value');
        await Promise.resolve();
        await Promise.resolve();
      });

      await expect(write.mock.results[0]?.value).rejects.toThrow('Stale copy request');
      expect(writeText).toHaveBeenCalledWith('newer value');
    } finally {
      Object.defineProperty(globalThis, 'ClipboardItem', {
        value: origClipboardItem,
        configurable: true,
        writable: true,
      });
    }
  });
});
