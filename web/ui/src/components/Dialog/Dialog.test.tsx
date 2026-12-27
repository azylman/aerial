import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
import { Dialog } from './Dialog';

afterEach(cleanup);

describe('Dialog', () => {
  it('renders header, scrollable body, title, description, and closes via icon close button', () => {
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
            <Dialog.Body className="custom-body">Rollout details</Dialog.Body>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));

    const dialog = screen.getByRole('dialog', { name: 'Confirm deploy' });
    expect(dialog.className).toContain('popup-open');
    expect(dialog.className).toContain('overflow-y-auto');
    expect(dialog.querySelector('.custom-header')).not.toBeNull();
    expect(screen.getByText('Rollout details').className).toContain('custom-body');
    expect(screen.getByText('Rollout details').className).toContain('overflow-y-auto');
    expect(screen.getByText('This rolls out the latest image to the cluster.').className).toContain(
      'custom-desc',
    );
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Close dialog' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('preserves accessible name and sizing for custom close children and render prop buttons', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup>
            <Dialog.Title>Delete branch</Dialog.Title>
            <Dialog.Close className="custom-close">Dismiss</Dialog.Close>
            <Dialog.Close render={<Button variant="secondary">Cancel</Button>} />
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const dismiss = screen.getByRole('button', { name: 'Dismiss' });
    expect(dismiss.className).toContain('custom-close');

    const cancel = screen.getByRole('button', { name: 'Cancel' });
    expect(cancel.getAttribute('aria-label')).toBeNull();
    expect(cancel.className).not.toContain('size-8');
  });
});
