import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PortalContainerProvider } from '../../lib/PortalContainer';
import { Button } from '../Button/Button';
import { Toast, createToastManager, useToastManager } from './Toast';

afterEach(cleanup);

function ToastList({ forceTone }: { forceTone?: 'neutral' | 'info' | 'ok' | 'warn' | 'danger' }) {
  const { toasts } = useToastManager();
  return toasts.map((toast) => (
    <Toast.Root
      key={toast.id}
      toast={toast}
      {...(forceTone !== undefined ? { tone: forceTone } : {})}
      className={(s) => (s.expanded ? 't-expanded' : 't-collapsed')}
    >
      <Toast.Content className="custom-content">
        <div className="min-w-0 flex-1 space-y-0.5">
          {toast.title !== undefined ? (
            <Toast.Title className="custom-title">{toast.title}</Toast.Title>
          ) : null}
          {toast.description !== undefined ? (
            <Toast.Description className="custom-desc">{toast.description}</Toast.Description>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {toast.actionProps ? <Toast.Action /> : null}
          <Toast.Close />
        </div>
      </Toast.Content>
    </Toast.Root>
  ));
}

describe('Toast', () => {
  it('renders managed toasts in portal viewport with resolved tones, action, and close', () => {
    const manager = createToastManager();
    const onUndo = vi.fn();
    const host = document.createElement('div');
    document.body.appendChild(host);

    render(
      <PortalContainerProvider container={host}>
        <Toast.Provider toastManager={manager}>
          <Toast.Portal>
            <Toast.Viewport data-testid="toast-viewport" className="custom-vp">
              <ToastList />
            </Toast.Viewport>
          </Toast.Portal>
        </Toast.Provider>
      </PortalContainerProvider>,
    );

    const vp = screen.getByTestId('toast-viewport');
    expect(vp.className).toContain('z-[var(--ae-z-toast)]');
    expect(vp.className).toContain('custom-vp');
    expect(host.contains(vp)).toBe(true);

    act(() => {
      manager.add({
        title: 'Saved changes',
        description: 'Config synced to cluster.',
        type: 'ok',
        actionProps: { children: 'Undo', onClick: onUndo },
      });
      manager.add({
        title: 'Fallback neutral',
        type: 'custom-unknown',
      });
    });

    expect(screen.getByText('Saved changes').className).toContain('custom-title');
    expect(screen.getByText('Config synced to cluster.').className).toContain('custom-desc');
    expect(document.querySelector('[data-tone="ok"]')).not.toBeNull();
    expect(document.querySelector('[data-tone="neutral"]')).not.toBeNull();
    expect(document.querySelector('.custom-content')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
    expect(onUndo).toHaveBeenCalledTimes(1);

    fireEvent.mouseEnter(vp);
    const closeButtons = screen.getAllByRole('button', { name: 'Close notification' });
    fireEvent.click(closeButtons[0]!);
    expect(screen.queryByText('Fallback neutral')).toBeNull();
  });

  it('honors explicit tone override, explicit container, custom close, and render action', () => {
    const manager = createToastManager();
    const host = document.createElement('div');
    document.body.appendChild(host);

    function CustomList() {
      const { toasts } = useToastManager();
      return toasts.map((toast) => (
        <Toast.Root key={toast.id} toast={toast} tone="danger">
          <Toast.Title>{toast.title}</Toast.Title>
          <Toast.Action render={<Button size="sm">Retry</Button>} />
          <Toast.Close>Dismiss</Toast.Close>
        </Toast.Root>
      ));
    }

    render(
      <Toast.Provider toastManager={manager}>
        <Toast.Portal container={host}>
          <Toast.Viewport className={() => 'vp-cb'}>
            <CustomList />
          </Toast.Viewport>
        </Toast.Portal>
      </Toast.Provider>,
    );

    act(() => {
      manager.add({ title: 'Deploy failed', type: 'ok' });
    });

    expect(host.querySelector('[data-tone="danger"]')).not.toBeNull();
    expect(host.querySelector('.vp-cb')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Retry' }).className).not.toContain('bg-surface-elevated');
    const dismissButton = host.querySelector('button[data-type="ok"]:last-of-type') as HTMLButtonElement;
    expect(dismissButton).not.toBeNull();
    fireEvent.focus(dismissButton);
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeTruthy();
  });
});
