import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
import { Dialog, type DialogSize } from './Dialog';

afterEach(cleanup);

describe('Dialog', () => {
  it('renders header, body, title, description, and closes via icon close button', () => {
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
            <Dialog.Footer className="custom-footer">
              <Dialog.Close render={<Button variant="secondary">Cancel</Button>} />
            </Dialog.Footer>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));

    const dialog = screen.getByRole('dialog', { name: 'Confirm deploy' });
    expect(dialog.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(dialog.getAttribute('data-size')).toBe('md');
    expect(dialog.className).toContain('popup-open');
    const header = dialog.querySelector('.custom-header');
    expect(header?.className).toContain('z-[var(--ae-z-sticky)]');
    expect(header?.className).toContain('bg-[var(--ae-glass-card)]');
    expect(header?.className).toContain('backdrop-blur-md');
    expect(header?.className).toContain('border-[var(--ae-glass-dialog-border)]');
    expect(header?.className).not.toContain('bg-transparent');
    const footer = dialog.querySelector('.custom-footer');
    expect(footer).not.toBeNull();
    expect(footer?.className).toContain('border-[var(--ae-glass-dialog-border)]');
    expect(footer?.className).toContain('bg-transparent');
    expect(footer?.className).not.toContain('bg-surface');
    expect(screen.getByText('Rollout details').className).toContain('custom-body');
    expect(screen.getByText('This rolls out the latest image to the cluster.').className).toContain(
      'custom-desc',
    );
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();

    const closeBtn = screen.getByRole('button', { name: 'Close dialog' });
    expect(closeBtn.querySelector('svg')?.getAttribute('data-name')).toBe('x');
    fireEvent.click(closeBtn);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each<[DialogSize, string]>([
    ['md', 'w-[min(520px,calc(100vw-2rem))]'],
    ['lg', 'w-[min(760px,calc(100vw-2rem))]'],
    ['fullscreen', 'h-[100dvh]'],
  ])('applies size=%s classes and data-size on Dialog.Popup', (size, expectedClass) => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup size={size} data-testid="sized-dialog">
            <Dialog.Title>Sized dialog</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const popup = screen.getByTestId('sized-dialog');
    expect(popup.getAttribute('data-size')).toBe(size);
    expect(popup.className).toContain(expectedClass);
    if (size === 'fullscreen') {
      expect(popup.className).toContain('safe-pt');
      expect(popup.className).toContain('safe-pb');
    } else {
      expect(popup.className).not.toContain('safe-pt');
      expect(popup.className).not.toContain('safe-pb');
    }
  });

  it('omits fullscreen safe-area padding when flush={true}', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup size="fullscreen" flush data-testid="flush-fullscreen-dialog">
            <Dialog.Title>Edge-to-edge preview</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const popup = screen.getByTestId('flush-fullscreen-dialog');
    expect(popup.className).toContain('p-0');
    expect(popup.className).not.toContain('safe-pt');
    expect(popup.className).not.toContain('safe-pb');
  });

  it('applies flush padding reset when flush={true} on Dialog.Popup', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup flush data-testid="flush-dialog">
            <Dialog.Title>Media preview</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const popup = screen.getByTestId('flush-dialog');
    expect(popup.getAttribute('data-flush')).toBe('true');
    expect(popup.className).toContain('overflow-hidden');
    expect(popup.className).toContain('p-0');
  });

  it('centers Dialog.Popup by default', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup size="lg" data-testid="centered-dialog">
            <Dialog.Title>Search</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const popup = screen.getByTestId('centered-dialog');
    expect(popup.className).toContain('top-1/2');
    expect(popup.className).toContain('-translate-y-1/2');
  });

  it('preserves accessible name and sizing for custom close children and render prop buttons', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup>
            <Dialog.Title>Delete branch</Dialog.Title>
            <Dialog.Close className="custom-close">Dismiss</Dialog.Close>
            <Dialog.Close render={<Button variant="secondary" size="sm">Cancel</Button>} />
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const dismiss = screen.getByRole('button', { name: 'Dismiss' });
    expect(dismiss.className).toContain('custom-close');

    const cancel = screen.getByRole('button', { name: 'Cancel' });
    expect(cancel.getAttribute('aria-label')).toBeNull();
    expect(cancel.className).not.toContain('h-9');
    expect(cancel.className).not.toContain('px-4');
  });

  it('allows overriding data-prevent-screen-swipe on Dialog.Popup', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop />
          <Dialog.Popup data-prevent-screen-swipe="false">
            <Dialog.Title>Swipeable dialog</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    expect(
      screen.getByRole('dialog', { name: 'Swipeable dialog' }).getAttribute('data-prevent-screen-swipe'),
    ).toBe('false');
  });

  it('applies transitions and backdrop blur by default', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop data-testid="dialog-bd" />
          <Dialog.Popup data-testid="dialog-popup">
            <Dialog.Title>Animated dialog</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );
    const defaultBd = screen.getByTestId('dialog-bd');
    expect(defaultBd.className).toContain('backdrop-blur-sm');
    expect(defaultBd.className).toContain('transition-opacity');
    expect(defaultBd.className).toContain('ease-out');
    expect(defaultBd.className).toContain('data-[starting-style]:');
    expect(defaultBd.className).toContain('data-[ending-style]:');
    expect(defaultBd.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(defaultBd.classList.contains('transition-none')).toBe(false);

    const defaultPopup = screen.getByTestId('dialog-popup');
    expect(defaultPopup.className).toContain('bg-[image:var(--ae-glass-dialog-bg)]');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).toContain('duration-250');
    expect(defaultPopup.className).toContain('ease-spring');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.className).toContain('motion-reduce:transition-none');
    expect(defaultPopup.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
  });
});
