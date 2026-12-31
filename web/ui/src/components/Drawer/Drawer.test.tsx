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

  it('preserves transitions and backdrop blur by default and disables them via animated={false}', () => {
    const { unmount } = render(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop data-testid="drawer-bd" />
          <Drawer.Popup data-testid="drawer-popup">
            <Drawer.Title>Animated drawer</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );
    const defaultBd = screen.getByTestId('drawer-bd');
    expect(defaultBd.getAttribute('data-animated')).toBeNull();
    expect(defaultBd.className).toContain('backdrop-blur-sm');
    expect(defaultBd.className).toContain('transition-opacity');
    expect(defaultBd.className).toContain('duration-200');
    expect(defaultBd.className).toContain('ease-out');
    expect(defaultBd.className).toContain('data-[starting-style]:');
    expect(defaultBd.className).toContain('data-[ending-style]:');

    const defaultPopup = screen.getByTestId('drawer-popup');
    expect(defaultPopup.getAttribute('data-animated')).toBeNull();
    expect(defaultPopup.className).toContain('backdrop-blur-md');
    expect(defaultPopup.className).toContain('transition-[translate,opacity,visibility]');
    expect(defaultPopup.className).toContain('duration-300');
    expect(defaultPopup.className).toContain('ease-[cubic-bezier(0.16,1,0.3,1)]');
    expect(defaultPopup.className).toContain('data-[starting-style]:translate-x-full');
    expect(defaultPopup.className).toContain('data-[ending-style]:translate-x-full');
    unmount();

    const { unmount: unmountInstant } = render(
      <Drawer.Root open animated={false}>
        <Drawer.Portal>
          <Drawer.Backdrop data-testid="drawer-bd-instant" />
          <Drawer.Popup side="bottom" data-testid="drawer-popup-instant">
            <Drawer.Title>Instant drawer</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );
    const instantBd = screen.getByTestId('drawer-bd-instant');
    expect(instantBd.getAttribute('data-animated')).toBe('false');
    expect(instantBd.classList.contains('transition-none')).toBe(true);
    expect(instantBd.className).not.toContain('backdrop-blur-sm');
    expect(instantBd.className).not.toContain('transition-opacity');
    expect(instantBd.className).not.toContain('duration-');
    expect(instantBd.className).not.toContain('ease-');
    expect(instantBd.className).not.toContain('data-[starting-style]:');
    expect(instantBd.className).not.toContain('data-[ending-style]:');

    const instantPopup = screen.getByTestId('drawer-popup-instant');
    expect(instantPopup.getAttribute('data-animated')).toBe('false');
    expect(instantPopup.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(instantPopup.classList.contains('transition-none')).toBe(true);
    expect(instantPopup.className).not.toContain('backdrop-blur-md');
    expect(instantPopup.className).not.toContain('transition-[');
    expect(instantPopup.className).not.toContain('duration-');
    expect(instantPopup.className).not.toContain('ease-');
    expect(instantPopup.className).not.toContain('data-[starting-style]:');
    expect(instantPopup.className).not.toContain('data-[ending-style]:');
    expect(instantPopup.className).toContain('data-[closed]:translate-y-full');
    unmountInstant();

    render(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop animated={false} data-testid="drawer-bd-override" />
          <Drawer.Popup animated={false} side="left" data-testid="drawer-popup-override">
            <Drawer.Title>Override drawer</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );
    expect(screen.getByTestId('drawer-bd-override').getAttribute('data-animated')).toBe('false');
    expect(screen.getByTestId('drawer-bd-override').className).not.toContain('backdrop-blur-sm');
    const overridePopup = screen.getByTestId('drawer-popup-override');
    expect(overridePopup.getAttribute('data-animated')).toBe('false');
    expect(overridePopup.classList.contains('transition-none')).toBe(true);
    expect(overridePopup.className).not.toContain('backdrop-blur-md');
    expect(overridePopup.className).not.toContain('data-[starting-style]:');
  });

  it('renders a grabber handle only when showHandle is true on a bottom drawer', () => {
    const { rerender } = render(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup side="bottom" showHandle>
            <Drawer.Title>Bottom sheet</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const bottomPopup = screen.getByRole('dialog', { name: 'Bottom sheet' });
    expect(bottomPopup.getAttribute('data-show-handle')).toBe('true');
    const handle = bottomPopup.querySelector('[data-slot="drawer-handle"]');
    expect(handle).not.toBeNull();
    expect(handle?.getAttribute('aria-hidden')).toBe('true');
    expect(handle?.className).toContain('rounded-full');
    expect(handle?.className).toContain('bg-border');

    rerender(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup side="right" showHandle>
            <Drawer.Title>Side drawer</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const rightPopup = screen.getByRole('dialog', { name: 'Side drawer' });
    expect(rightPopup.getAttribute('data-show-handle')).toBeNull();
    expect(rightPopup.querySelector('[data-slot="drawer-handle"]')).toBeNull();

    rerender(
      <Drawer.Root open>
        <Drawer.Portal>
          <Drawer.Backdrop />
          <Drawer.Popup side="bottom">
            <Drawer.Title>Plain bottom sheet</Drawer.Title>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const plainBottom = screen.getByRole('dialog', { name: 'Plain bottom sheet' });
    expect(plainBottom.getAttribute('data-show-handle')).toBeNull();
    expect(plainBottom.querySelector('[data-slot="drawer-handle"]')).toBeNull();
  });
});
