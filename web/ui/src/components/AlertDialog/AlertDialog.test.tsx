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
    expect(screen.getByText('Action cannot be undone.').className).toContain('custom-body');
    expect(screen.getByText('This permanently removes the staging namespace.').className).toContain(
      'custom-desc',
    );
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Keep' }).className).toContain('custom-close');

    const closeBtn = screen.getByRole('button', { name: 'Close alert dialog' });
    expect(closeBtn.querySelector('svg')?.getAttribute('data-name')).toBe('x');
    fireEvent.click(closeBtn);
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

  it('applies transitions and backdrop blur by default', () => {
    render(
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
    expect(defaultBd.className).toContain('backdrop-blur-sm');
    expect(defaultBd.className).toContain('transition-opacity');
    expect(defaultBd.className).toContain('ease-out');
    expect(defaultBd.className).toContain('data-[starting-style]:');
    expect(defaultBd.className).toContain('data-[ending-style]:');

    const defaultPopup = screen.getByTestId('alert-popup');
    expect(defaultPopup.className).toContain('duration-250');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.className).toContain('motion-reduce:transition-none');
    expect(defaultPopup.className).toContain('[[data-motion=reduced]_&]:transition-none');
  });
});
