import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Dialog } from './Dialog';

afterEach(cleanup);

describe('Dialog', () => {
  it('opens on trigger click, renders header/title/description, and closes via icon close button', () => {
    render(
      <Dialog.Root>
        <Dialog.Trigger>Open settings</Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Backdrop className="custom-backdrop" />
          <Dialog.Popup className={(state) => (state.open ? 'popup-open' : 'popup-closed')}>
            <Dialog.Header className="custom-header">
              <div>
                <Dialog.Title className="custom-title">Confirm deploy</Dialog.Title>
                <Dialog.Description className="custom-desc">
                  This rolls out the latest image to the cluster.
                </Dialog.Description>
              </div>
              <Dialog.Close />
            </Dialog.Header>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));

    const dialog = screen.getByRole('dialog', { name: 'Confirm deploy' });
    expect(dialog.className).toContain('popup-open');
    expect(dialog.querySelector('.custom-header')).not.toBeNull();
    expect(screen.getByText('This rolls out the latest image to the cluster.').className).toContain(
      'custom-desc',
    );
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Close dialog' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('supports controlled open/onOpenChange and custom close label', () => {
    const onOpenChange = vi.fn();
    const { rerender } = render(
      <Dialog.Root open onOpenChange={onOpenChange}>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup>
            <Dialog.Title>Delete branch</Dialog.Title>
            <Dialog.Close className="custom-close">Cancel</Dialog.Close>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    expect(screen.getByRole('dialog', { name: 'Delete branch' })).not.toBeNull();
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    expect(cancel.className).toContain('custom-close');
    fireEvent.click(cancel);
    expect(onOpenChange).toHaveBeenCalledWith(false, expect.anything());

    rerender(
      <Dialog.Root open={false} onOpenChange={onOpenChange}>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup>
            <Dialog.Title>Delete branch</Dialog.Title>
            <Dialog.Close>Cancel</Dialog.Close>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
