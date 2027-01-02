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
    expect(vp.className).toContain('focus-visible:ring-2');
    expect(vp.className).toContain('focus-visible:ring-accent');
    expect(vp.className).toContain('safe-right-4');
    expect(vp.className).not.toMatch(/(?<![:-])outline-none/);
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
    const okToast = document.querySelector('[data-tone="ok"]');
    const neutralToast = document.querySelector('[data-tone="neutral"]');
    expect(okToast?.className).toContain('t-collapsed');
    expect(okToast?.className).toContain('rounded-lg');
    expect(okToast?.className).toContain('data-[limited]:hidden');
    expect(okToast?.className).toContain('border-ok-border');
    expect(okToast?.className).toContain('focus-visible:ring-2');
    expect(okToast?.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(okToast?.className).not.toMatch(/(?<![:-])outline-none/);
    expect(neutralToast?.className).toContain('border-border');
    expect(document.querySelector('.custom-content')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
    expect(onUndo).toHaveBeenCalledTimes(1);

    fireEvent.mouseEnter(vp);
    const closeButtons = screen.getAllByRole('button', { name: 'Close notification' });
    expect(closeButtons[0]?.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('x');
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

    expect(host.querySelector('[data-tone="danger"]')?.className).toContain('border-danger-border');
    expect(host.querySelector('.vp-cb')?.className).toContain('z-[var(--ae-z-toast)]');
    expect(screen.getByRole('button', { name: 'Retry' }).className).not.toContain('bg-surface-elevated');
    // Base UI keeps Toast.Close aria-hidden until hovered/expanded or focused.
    const closeBtn = Array.from(host.querySelectorAll('button')).find((b) => b.textContent === 'Dismiss');
    expect(closeBtn?.getAttribute('aria-hidden')).toBe('true');
    fireEvent.focus(closeBtn!);
    expect(screen.getByRole('button', { name: 'Dismiss' }).getAttribute('aria-hidden')).toBe('false');
  });

  it('hides excess toasts marked data-limited when provider limit is exceeded', () => {
    const manager = createToastManager();
    const host = document.createElement('div');
    document.body.appendChild(host);

    render(
      <Toast.Provider toastManager={manager} limit={2}>
        <Toast.Portal container={host}>
          <Toast.Viewport data-testid="limit-vp">
            <ToastList />
          </Toast.Viewport>
        </Toast.Portal>
      </Toast.Provider>,
    );

    let thirdId = '';
    act(() => {
      manager.add({ title: 'First toast', type: 'info' });
      manager.add({ title: 'Second toast', type: 'info' });
      thirdId = manager.add({ title: 'Third toast', type: 'info' });
    });

    const limited = host.querySelectorAll('[data-limited]');
    expect(limited.length).toBe(1);
    expect(limited[0]?.textContent).toContain('First toast');
    expect(limited[0]?.className).toContain('data-[limited]:hidden');
    expect(limited[0]?.hasAttribute('inert')).toBe(true);

    act(() => {
      manager.close(thirdId);
    });

    expect(host.querySelectorAll('[data-limited]').length).toBe(0);
  });

  it('supports touchTarget on Toast.Action and Toast.Close', () => {
    const manager = createToastManager();
    const host = document.createElement('div');
    document.body.appendChild(host);

    function TouchList() {
      const { toasts } = useToastManager();
      return toasts.map((toast) => (
        <Toast.Root key={toast.id} toast={toast}>
          <Toast.Title>{toast.title}</Toast.Title>
          <Toast.Action touchTarget>Undo</Toast.Action>
          <Toast.Close touchTarget />
        </Toast.Root>
      ));
    }

    render(
      <Toast.Provider toastManager={manager}>
        <Toast.Portal container={host}>
          <Toast.Viewport>
            <TouchList />
          </Toast.Viewport>
        </Toast.Portal>
      </Toast.Provider>,
    );

    act(() => {
      manager.add({ title: 'Updated', type: 'ok' });
    });

    const undo = screen.getByRole('button', { name: 'Undo' });
    expect(undo.getAttribute('data-touch-target')).toBe('true');
    expect(undo.className).toContain('min-h-12');
    expect(undo.className).not.toContain('pointer-coarse:min-h-11');
    const closeBtn = Array.from(host.querySelectorAll('button')).find(
      (b) => b.getAttribute('aria-label') === 'Close notification',
    );
    expect(closeBtn?.getAttribute('data-touch-target')).toBe('true');
    expect(closeBtn?.className).toContain('after:min-h-12');
    expect(closeBtn?.className).not.toContain('pointer-coarse:after:min-h-11');
  });
});
