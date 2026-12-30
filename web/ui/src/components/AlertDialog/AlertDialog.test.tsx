import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
import { AlertDialog } from './AlertDialog';

afterEach(cleanup);

describe('AlertDialog', () => {
  it('renders header, body, footer, title, description, and closes via icon close button', () => {
    render(
      <AlertDialog.Root>
        <AlertDialog.Trigger>Delete cluster</AlertDialog.Trigger>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop className="custom-backdrop" />
          <AlertDialog.Popup className={(state) => (state.open ? 'popup-open' : 'popup-closed')}>
            <AlertDialog.Header className="custom-header">
              <div>
                <AlertDialog.Title className="custom-title">Confirm deletion</AlertDialog.Title>
                <AlertDialog.Description className="custom-desc">
                  This permanently removes the staging namespace.
                </AlertDialog.Description>
              </div>
              <AlertDialog.Close />
            </AlertDialog.Header>
            <AlertDialog.Body className="custom-body">Action cannot be undone.</AlertDialog.Body>
            <AlertDialog.Footer className="custom-footer">
              <AlertDialog.Close className="custom-close">Keep</AlertDialog.Close>
            </AlertDialog.Footer>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Delete cluster' }));

    const dialog = screen.getByRole('alertdialog', { name: 'Confirm deletion' });
    expect(dialog.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(dialog.className).toContain('popup-open');
    expect(dialog.querySelector('.custom-header')).not.toBeNull();
    expect(dialog.querySelector('.custom-footer')).not.toBeNull();
    expect(screen.getByText('Action cannot be undone.').className).toContain('custom-body');
    expect(screen.getByText('This permanently removes the staging namespace.').className).toContain(
      'custom-desc',
    );
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Keep' }).className).toContain('custom-close');

    fireEvent.click(screen.getByRole('button', { name: 'Close alert dialog' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('preserves accessible name and sizing for render prop buttons and string classNames', () => {
    render(
      <AlertDialog.Root open>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop className={(state) => (state.open ? 'bd-open' : 'bd-closed')} />
          <AlertDialog.Popup className="static-popup">
            <AlertDialog.Title>Revoke token</AlertDialog.Title>
            <AlertDialog.Footer>
              <AlertDialog.Close render={<Button variant="secondary" size="sm">Cancel</Button>} />
              <AlertDialog.Close render={<Button variant="danger" size="sm">Revoke</Button>} />
            </AlertDialog.Footer>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );

    expect(document.querySelector('.bd-open')).not.toBeNull();
    expect(screen.getByRole('alertdialog').className).toContain('static-popup');

    const cancel = screen.getByRole('button', { name: 'Cancel' });
    expect(cancel.getAttribute('aria-label')).toBeNull();
    expect(cancel.className).not.toContain('h-9');
    expect(cancel.className).not.toContain('px-4');
  });

  it('allows overriding data-prevent-screen-swipe on AlertDialog.Popup', () => {
    render(
      <AlertDialog.Root open>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop />
          <AlertDialog.Popup data-prevent-screen-swipe="false">
            <AlertDialog.Title>Swipeable alert</AlertDialog.Title>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );

    expect(
      screen.getByRole('alertdialog', { name: 'Swipeable alert' }).getAttribute('data-prevent-screen-swipe'),
    ).toBe('false');
  });

  it('preserves transitions and backdrop blur by default and disables them via animated={false}', () => {
    const { unmount } = render(
      <AlertDialog.Root open>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop data-testid="alert-bd" />
          <AlertDialog.Popup data-testid="alert-popup">
            <AlertDialog.Title>Animated alert</AlertDialog.Title>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );
    const defaultBd = screen.getByTestId('alert-bd');
    expect(defaultBd.getAttribute('data-animated')).toBeNull();
    expect(defaultBd.className).toContain('backdrop-blur-sm');
    expect(defaultBd.className).toContain('transition-opacity');
    expect(defaultBd.className).toContain('duration-200');
    expect(defaultBd.className).toContain('ease-out');
    expect(defaultBd.className).toContain('data-[starting-style]:');
    expect(defaultBd.className).toContain('data-[ending-style]:');

    const defaultPopup = screen.getByTestId('alert-popup');
    expect(defaultPopup.getAttribute('data-animated')).toBeNull();
    expect(defaultPopup.className).toContain('backdrop-blur-md');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).toContain('duration-200');
    expect(defaultPopup.className).toContain('ease-out');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    unmount();

    const { unmount: unmountInstant } = render(
      <AlertDialog.Root open animated={false}>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop data-testid="alert-bd-instant" />
          <AlertDialog.Popup data-testid="alert-popup-instant">
            <AlertDialog.Title>Instant alert</AlertDialog.Title>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );
    const instantBd = screen.getByTestId('alert-bd-instant');
    expect(instantBd.getAttribute('data-animated')).toBe('false');
    expect(instantBd.classList.contains('transition-none')).toBe(true);
    expect(instantBd.className).not.toContain('backdrop-blur-sm');
    expect(instantBd.className).not.toContain('transition-opacity');
    expect(instantBd.className).not.toContain('duration-');
    expect(instantBd.className).not.toContain('ease-');
    expect(instantBd.className).not.toContain('data-[starting-style]:');
    expect(instantBd.className).not.toContain('data-[ending-style]:');

    const instantPopup = screen.getByTestId('alert-popup-instant');
    expect(instantPopup.getAttribute('data-animated')).toBe('false');
    expect(instantPopup.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(instantPopup.classList.contains('transition-none')).toBe(true);
    expect(instantPopup.className).not.toContain('backdrop-blur-md');
    expect(instantPopup.className).not.toContain('transition-[');
    expect(instantPopup.className).not.toContain('duration-');
    expect(instantPopup.className).not.toContain('ease-');
    expect(instantPopup.className).not.toContain('data-[starting-style]:');
    expect(instantPopup.className).not.toContain('data-[ending-style]:');
    unmountInstant();

    render(
      <AlertDialog.Root open>
        <AlertDialog.Portal>
          <AlertDialog.Backdrop animated={false} data-testid="alert-bd-override" />
          <AlertDialog.Popup animated={false} data-testid="alert-popup-override">
            <AlertDialog.Title>Override alert</AlertDialog.Title>
          </AlertDialog.Popup>
        </AlertDialog.Portal>
      </AlertDialog.Root>,
    );
    expect(screen.getByTestId('alert-bd-override').getAttribute('data-animated')).toBe('false');
    expect(screen.getByTestId('alert-bd-override').className).not.toContain('backdrop-blur-sm');
    const overridePopup = screen.getByTestId('alert-popup-override');
    expect(overridePopup.getAttribute('data-animated')).toBe('false');
    expect(overridePopup.classList.contains('transition-none')).toBe(true);
    expect(overridePopup.className).not.toContain('backdrop-blur-md');
  });
});
