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
    expect(dialog.className).toContain('z-[var(--ae-z-dialog)]');
    expect(dialog.querySelector('.custom-header')).not.toBeNull();
    expect(dialog.querySelector('.custom-footer')).not.toBeNull();
    expect(dialog.querySelector('.custom-footer')?.className).toContain('border-t');
    expect(dialog.querySelector('.custom-footer')?.className).toContain('border-border');
    expect(screen.getByText('Rollout details').className).toContain('custom-body');
    expect(screen.getByText('This rolls out the latest image to the cluster.').className).toContain(
      'custom-desc',
    );
    const backdrop = document.querySelector('.custom-backdrop');
    expect(backdrop).not.toBeNull();
    expect(backdrop?.className).toContain('z-[var(--ae-z-dialog)]');

    fireEvent.click(screen.getByRole('button', { name: 'Close dialog' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each<[DialogSize, string]>([
    ['sm', 'w-[min(420px,calc(100vw-2rem))]'],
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

  it('preserves transitions and backdrop blur by default and disables them via animated={false}', () => {
    const { unmount } = render(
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
    expect(defaultBd.getAttribute('data-animated')).toBeNull();
    expect(defaultBd.className).toContain('backdrop-blur-sm');
    expect(defaultBd.className).toContain('transition-opacity');
    expect(defaultBd.className).toContain('duration-200');
    expect(defaultBd.className).toContain('ease-out');
    expect(defaultBd.className).toContain('data-[starting-style]:');
    expect(defaultBd.className).toContain('data-[ending-style]:');
    expect(defaultBd.classList.contains('transition-none')).toBe(false);

    const defaultPopup = screen.getByTestId('dialog-popup');
    expect(defaultPopup.getAttribute('data-animated')).toBeNull();
    expect(defaultPopup.className).toContain('bg-[image:var(--ae-glass-dialog-bg)]');
    expect(defaultPopup.className).toContain('backdrop-blur-[26px]');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).toContain('duration-250');
    expect(defaultPopup.className).toContain('ease-[var(--ae-ease-spring)]');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
    unmount();

    const { unmount: unmountInstant } = render(
      <Dialog.Root open animated={false}>
        <Dialog.Portal>
          <Dialog.Backdrop data-testid="dialog-bd-instant" />
          <Dialog.Popup data-testid="dialog-popup-instant">
            <Dialog.Title>Instant dialog</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );
    const instantBd = screen.getByTestId('dialog-bd-instant');
    expect(instantBd.getAttribute('data-animated')).toBe('false');
    expect(instantBd.classList.contains('transition-none')).toBe(true);
    expect(instantBd.className).not.toContain('backdrop-blur-sm');
    expect(instantBd.className).not.toContain('transition-opacity');
    expect(instantBd.className).not.toContain('duration-');
    expect(instantBd.className).not.toContain('ease-');
    expect(instantBd.className).not.toContain('data-[starting-style]:');
    expect(instantBd.className).not.toContain('data-[ending-style]:');

    const instantPopup = screen.getByTestId('dialog-popup-instant');
    expect(instantPopup.getAttribute('data-animated')).toBe('false');
    expect(instantPopup.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(instantPopup.classList.contains('transition-none')).toBe(true);
    expect(instantPopup.classList.contains('bg-surface')).toBe(true);
    expect(instantPopup.className).not.toContain('bg-[image:var(--ae-glass-dialog-bg)]');
    expect(instantPopup.className).not.toContain('backdrop-blur-[26px]');
    expect(instantPopup.className).not.toContain('transition-[');
    expect(instantPopup.className).not.toContain('duration-');
    expect(instantPopup.className).not.toContain('ease-');
    expect(instantPopup.className).not.toContain('data-[starting-style]:');
    expect(instantPopup.className).not.toContain('data-[ending-style]:');
    unmountInstant();

    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Backdrop animated={false} data-testid="dialog-bd-override" />
          <Dialog.Popup animated={false} data-testid="dialog-popup-override">
            <Dialog.Title>Override dialog</Dialog.Title>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );
    expect(screen.getByTestId('dialog-bd-override').getAttribute('data-animated')).toBe('false');
    expect(screen.getByTestId('dialog-bd-override').className).not.toContain('backdrop-blur-sm');
    const overridePopup = screen.getByTestId('dialog-popup-override');
    expect(overridePopup.getAttribute('data-animated')).toBe('false');
    expect(overridePopup.classList.contains('transition-none')).toBe(true);
    expect(overridePopup.className).not.toContain('backdrop-blur-[26px]');
  });
});
