import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
import { Drawer } from './Drawer';

afterEach(cleanup);

describe('Drawer', () => {
  it('renders defaults with right side, md size, className pass-through, and icon close button', () => {
    render(
      <Drawer.Root>
        <Drawer.Trigger>Open drawer</Drawer.Trigger>
        <Drawer.Portal>
          <Drawer.Backdrop className="custom-backdrop" />
          <Drawer.Popup className={(state) => (state.open ? 'drawer-open' : 'drawer-closed')}>
            <Drawer.Header className="custom-header">
              <Drawer.Title className="custom-title">Diagnostics</Drawer.Title>
              <Drawer.Close />
            </Drawer.Header>
            <Drawer.Body className="custom-body">Service healthy</Drawer.Body>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open drawer' }));

    const popup = screen.getByRole('dialog', { name: 'Diagnostics' });
    expect(popup.getAttribute('data-side')).toBe('right');
    expect(popup.getAttribute('data-size')).toBe('md');
    expect(popup.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(popup.className).toContain('drawer-open');
    expect(popup.querySelector('.custom-header')).not.toBeNull();
    expect(screen.getByText('Service healthy').className).toContain('custom-body');
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Close drawer' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('forwards side and size variants, keeps custom close text, and preserves render button semantics', () => {
    const { rerender } = render(
      <Drawer.Root open={false}>
        <Drawer.Portal keepMounted>
          <Drawer.Backdrop />
          <Drawer.Popup side="bottom" size="sm" data-testid="sheet">
            <Drawer.Title>Mobile Sheet</Drawer.Title>
            <Drawer.Body>Kept mounted body</Drawer.Body>
            <Drawer.Close className="custom-close">Done</Drawer.Close>
            <Drawer.Close render={<Button variant="secondary">Dismiss</Button>} />
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const closedPopup = screen.getByTestId('sheet');
    expect(closedPopup.getAttribute('data-side')).toBe('bottom');
    expect(closedPopup.getAttribute('data-size')).toBe('sm');

    rerender(
      <Drawer.Root open>
        <Drawer.Portal keepMounted>
          <Drawer.Backdrop />
          <Drawer.Popup side="left" size="sm" data-testid="sheet">
            <Drawer.Title>Mobile Sheet</Drawer.Title>
            <Drawer.Body>Kept mounted body</Drawer.Body>
            <Drawer.Close className="custom-close">Done</Drawer.Close>
            <Drawer.Close render={<Button variant="secondary" size="sm">Dismiss</Button>} />
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const openPopup = screen.getByRole('dialog', { name: 'Mobile Sheet' });
    expect(openPopup.getAttribute('data-side')).toBe('left');
    expect(screen.getByRole('button', { name: 'Done' }).className).toContain('custom-close');

    const dismiss = screen.getByRole('button', { name: 'Dismiss' });
    expect(dismiss.getAttribute('aria-label')).toBeNull();
    expect(dismiss.className).not.toContain('h-9');
    expect(dismiss.className).not.toContain('px-4');
  });

  it('allows overriding data-prevent-screen-swipe on Drawer.Popup', () => {
    render(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup data-prevent-screen-swipe="false">
            <Drawer.Title>Swipeable drawer</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    expect(
      screen.getByRole('dialog', { name: 'Swipeable drawer' }).getAttribute('data-prevent-screen-swipe'),
    ).toBe('false');
  });
});
