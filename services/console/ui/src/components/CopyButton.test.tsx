import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CopyButton } from './CopyButton';

const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  writeText.mockReset();
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const button = (): HTMLElement => screen.getByRole('button');

async function click(): Promise<void> {
  await act(async () => {
    fireEvent.click(button());
    await Promise.resolve();
  });
}

describe('CopyButton', () => {
  it.each([
    {
      name: 'copies and shows the copied state',
      text: 'post the digest',
      write: 'ok',
      wantWrites: ['post the digest'],
      wantText: 'COPIED',
      wantCopied: true,
    },
    {
      name: 'empty text is a no-op',
      text: '',
      write: 'ok',
      wantWrites: [],
      wantText: 'COPY',
      wantCopied: false,
    },
    {
      name: 'clipboard failure keeps the idle state',
      text: 'x',
      write: 'reject',
      wantWrites: ['x'],
      wantText: 'COPY',
      wantCopied: false,
    },
  ] as const)('$name', async ({ text, write, wantWrites, wantText, wantCopied }) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    writeText.mockImplementation(() => (write === 'ok' ? Promise.resolve() : Promise.reject(new Error('denied'))));
    render(<CopyButton text={text} ariaLabel="Copy prompt text" className="prompt-copy-btn" />);
    expect(screen.getByRole('button', { name: 'Copy prompt text' })).toBeTruthy();
    await click();
    expect(writeText.mock.calls.map(([t]) => t)).toEqual(wantWrites);
    expect(button().textContent?.trim()).toBe(wantText);
    if (write === 'reject' || text === '') {
      expect(screen.getByRole('button', { name: 'Copy prompt text' })).toBeTruthy();
    }
    expect(button().classList.contains('prompt-copy-btn')).toBe(true);
    expect(button().classList.contains('copied')).toBe(wantCopied);
    expect(warn).toHaveBeenCalledTimes(write === 'reject' ? 1 : 0);
  });

  it('reverts after the copied delay, restarting it on a second copy', async () => {
    writeText.mockResolvedValue(undefined);
    render(<CopyButton text="t" ariaLabel="Copy prompt text" className="prompt-copy-btn" />);
    await click();
    act(() => vi.advanceTimersByTime(1000));
    await click();
    act(() => vi.advanceTimersByTime(1000));
    expect(button().textContent?.trim()).toBe('COPIED');
    act(() => vi.advanceTimersByTime(800));
    expect(button().textContent?.trim()).toBe('COPY');
    expect(button().classList.contains('prompt-copy-btn')).toBe(true);
    expect(button().classList.contains('copied')).toBe(false);
  });

  it('clears a pending revert on unmount', async () => {
    writeText.mockResolvedValue(undefined);
    const { unmount } = render(<CopyButton text="t" ariaLabel="Copy prompt text" className="prompt-copy-btn" />);
    await click();
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});
