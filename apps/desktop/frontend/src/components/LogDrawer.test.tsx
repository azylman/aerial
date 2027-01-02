import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useDesktopStore } from '../store/desktopStore';
import LogDrawer from './LogDrawer';

function mockClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, 'clipboard', {
    value: { writeText },
    configurable: true,
    writable: true,
  });
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  useDesktopStore.getState().resetStore();
});

describe('LogDrawer', () => {
  it('auto-scrolls log output to the bottom when logs load and update', () => {
    let fakeScrollHeight = 420;
    vi.spyOn(HTMLPreElement.prototype, 'scrollHeight', 'get').mockImplementation(
      () => fakeScrollHeight,
    );

    useDesktopStore.getState().setLogsState({ kind: 'loading' });
    render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);

    expect(screen.queryByRole('log', { name: 'Log output' })).toBeNull();
    expect(
      screen.getAllByRole('status').some((el) => el.textContent?.includes('Loading logs…')),
    ).toBe(true);

    act(() => {
      useDesktopStore.getState().setLogsState({
        kind: 'ready',
        lines: ['line 1', 'line 2'],
      });
    });

    const pre = screen.getByRole('log', { name: 'Log output' });
    expect(pre.getAttribute('tabindex')).toBe('0');
    expect(pre.scrollTop).toBe(420);

    fakeScrollHeight = 860;
    act(() => {
      useDesktopStore.getState().setLogsState({
        kind: 'ready',
        lines: ['line 1', 'line 2', 'line 3'],
      });
    });

    expect(pre.scrollTop).toBe(860);
  });

  it('disables Copy when logs are loading, empty, or errored', () => {
    useDesktopStore.getState().setLogsState({ kind: 'loading' });
    const { rerender } = render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);

    expect((screen.getByRole('button', { name: 'Copy Logs' }) as HTMLButtonElement).disabled).toBe(true);

    act(() => {
      useDesktopStore.getState().setLogsState({ kind: 'ready', lines: [] });
    });
    rerender(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);
    expect((screen.getByRole('button', { name: 'Copy Logs' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText('No log entries yet.')).toBeTruthy();

    act(() => {
      useDesktopStore.getState().setLogsState({ kind: 'error', message: 'boom' });
    });
    rerender(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);
    expect((screen.getByRole('button', { name: 'Copy Logs' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('places Copy before Refresh, writes joined lines to clipboard, and resets label after 1500ms', async () => {
    vi.useFakeTimers();
    const writeText = vi.fn(async () => undefined);
    mockClipboard(writeText);

    useDesktopStore.getState().setLogsState({
      kind: 'ready',
      lines: ['k3s ready', 'aerial-eri healthy'],
    });

    const { unmount } = render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);
    const actions = within(screen.getByRole('toolbar', { name: 'Log actions' })).getAllByRole('button');
    expect(actions[0]?.textContent).toBe('Copy Logs');
    expect(actions[1]?.textContent).toBe('Refresh');

    const copyBtn = screen.getByRole('button', { name: 'Copy Logs' }) as HTMLButtonElement;
    expect(copyBtn.disabled).toBe(false);

    await act(async () => {
      fireEvent.click(copyBtn);
      await Promise.resolve();
    });

    expect(writeText).toHaveBeenCalledWith('k3s ready\naerial-eri healthy');
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
    expect(
      screen.getAllByRole('status').some((el) => el.textContent === 'Logs copied'),
    ).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1499);
    });
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByRole('button', { name: 'Copy Logs' })).toBeTruthy();

    // Repeat click resets timer and unmounts cleanly without pending timer leaks.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Logs' }));
      await Promise.resolve();
    });
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
    unmount();
    act(() => {
      vi.advanceTimersByTime(1500);
    });
  });

  it('handles clipboard rejection gracefully without throwing or showing Copied', async () => {
    const writeText = vi.fn(async () => {
      throw new Error('clipboard denied');
    });
    mockClipboard(writeText);

    useDesktopStore.getState().setLogsState({
      kind: 'ready',
      lines: ['first line'],
    });

    render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Logs' }));
      await Promise.resolve();
    });

    expect(writeText).toHaveBeenCalledWith('first line');
    expect(screen.getByRole('button', { name: 'Copy Logs' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull();
    expect(
      screen.getAllByRole('status').some((el) => el.textContent === 'Failed to copy logs'),
    ).toBe(true);
  });

  it('copies diagnostics with brief Copied feedback and invokes onOpenLogFolder', async () => {
    vi.useFakeTimers();
    const writeText = vi.fn(async () => undefined);
    mockClipboard(writeText);
    const onCopyDiagnostics = vi.fn(async () => 'Aerial Desktop Diagnostics\nVM State: running\n');
    const onOpenLogFolder = vi.fn();

    useDesktopStore.getState().setLogsState({ kind: 'ready', lines: ['line 1'] });

    render(
      <LogDrawer
        onRefresh={vi.fn()}
        onClose={vi.fn()}
        onCopyDiagnostics={onCopyDiagnostics}
        onOpenLogFolder={onOpenLogFolder}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy Diagnostics' }));
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(onCopyDiagnostics).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledWith('Aerial Desktop Diagnostics\nVM State: running\n');
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByRole('button', { name: 'Copy Diagnostics' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Show in Finder' }));
    expect(onOpenLogFolder).toHaveBeenCalledTimes(1);
  });

  it('pauses auto-scroll when user scrolls up and resumes when scrolled back near bottom', () => {
    let fakeScrollHeight = 500;
    const fakeClientHeight = 200;
    vi.spyOn(HTMLPreElement.prototype, 'scrollHeight', 'get').mockImplementation(
      () => fakeScrollHeight,
    );
    vi.spyOn(HTMLPreElement.prototype, 'clientHeight', 'get').mockImplementation(
      () => fakeClientHeight,
    );

    useDesktopStore.getState().setLogsOpen(true);
    render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);

    act(() => {
      useDesktopStore.getState().appendLogLine('[12:00:00] [install] first');
    });

    const pre = screen.getByRole('log', { name: 'Log output' }) as HTMLPreElement;
    expect(pre.scrollTop).toBe(500);

    // User scrolls up away from the bottom (500 - 200 - 100 = 200 > 24).
    pre.scrollTop = 100;
    fireEvent.scroll(pre);

    fakeScrollHeight = 560;
    act(() => {
      useDesktopStore.getState().appendLogLine('[12:00:01] [install] second');
    });
    expect(pre.scrollTop).toBe(100);

    // User scrolls back within 24px of the bottom (560 - 200 - 340 = 20 <= 24).
    pre.scrollTop = 340;
    fireEvent.scroll(pre);

    fakeScrollHeight = 620;
    act(() => {
      useDesktopStore.getState().appendLogLine('[12:00:02] [install] third');
    });
    expect(pre.scrollTop).toBe(620);
  });

  it('renders a modal backdrop, marks background content inert, and closes on Close or Escape', () => {
    const onClose = vi.fn();
    useDesktopStore.getState().setLogsState({ kind: 'ready', lines: ['line 1'] });

    const { container } = render(
      <>
        <button type="button">Outside Control</button>
        <LogDrawer onRefresh={vi.fn()} onClose={onClose} />
      </>,
    );

    const dialog = screen.getByRole('dialog', { name: 'Activity Logs' });
    const backdrop = document.body.querySelector('[data-open].fixed.inset-0');
    expect(backdrop).not.toBeNull();
    expect(
      Boolean(backdrop && (backdrop.compareDocumentPosition(dialog) & Node.DOCUMENT_POSITION_FOLLOWING)),
    ).toBe(true);

    const outsideButton = container.querySelector('button');
    expect(outsideButton?.textContent).toBe('Outside Control');
    expect(
      outsideButton?.hasAttribute('inert') ||
        Boolean(outsideButton?.closest('[aria-hidden="true"], [data-base-ui-inert], [inert]')),
    ).toBe(true);

    const closeButton = screen.getByRole('button', { name: 'Close logs' });
    expect(closeButton.textContent).toBe('Close');
    expect(closeButton.getAttribute('data-touch-target')).toBe('true');

    fireEvent.keyDown(dialog, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.click(closeButton);
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('supports arrow-key roving tabIndex in the Log actions toolbar', async () => {
    useDesktopStore.getState().setLogsState({ kind: 'ready', lines: ['line 1'] });
    render(<LogDrawer onRefresh={vi.fn()} onClose={vi.fn()} />);

    const toolbar = screen.getByRole('toolbar', { name: 'Log actions' });
    const [copyBtn, refreshBtn] = within(toolbar).getAllByRole('button');
    if (!copyBtn || !refreshBtn) {
      throw new Error('Expected Copy Logs and Refresh toolbar buttons');
    }
    expect(copyBtn.getAttribute('tabindex')).toBe('0');
    expect(refreshBtn.getAttribute('tabindex')).toBe('-1');

    copyBtn.focus();
    fireEvent.keyDown(copyBtn, { key: 'ArrowRight' });
    await waitFor(() => expect(document.activeElement).toBe(refreshBtn));
    expect(refreshBtn.getAttribute('tabindex')).toBe('0');
    expect(copyBtn.getAttribute('tabindex')).toBe('-1');
  });
});
