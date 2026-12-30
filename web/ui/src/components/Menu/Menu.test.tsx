import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { PortalContainerProvider } from '../../lib/PortalContainer';
import { Menu } from './Menu';

afterEach(cleanup);

function Example() {
  return (
    <Menu.Root>
      <Menu.Trigger>Actions</Menu.Trigger>
      <Menu.Portal>
        <Menu.Positioner className="custom-positioner">
          <Menu.Popup className="custom-popup">
            <Menu.Group>
              <Menu.GroupLabel className="custom-label">Operations</Menu.GroupLabel>
              <Menu.Item className="custom-item">Edit</Menu.Item>
              <Menu.Item disabled>Delete</Menu.Item>
            </Menu.Group>
            <Menu.Separator className="custom-sep" />
            <Menu.RadioGroup defaultValue="fast">
              <Menu.RadioItem value="fast" className="radio-fast">
                <span>Fast</span>
                <Menu.RadioItemIndicator className="radio-dot" />
              </Menu.RadioItem>
              <Menu.RadioItem value="safe">
                <span>Safe</span>
                <Menu.RadioItemIndicator>
                  <span data-testid="custom-radio-ind">S</span>
                </Menu.RadioItemIndicator>
              </Menu.RadioItem>
            </Menu.RadioGroup>
            <Menu.Separator />
            <Menu.CheckboxItem defaultChecked className="check-item">
              <span>Notifications</span>
              <Menu.CheckboxItemIndicator className="check-ind" />
            </Menu.CheckboxItem>
            <Menu.CheckboxItem defaultChecked>
              <span>Telemetry</span>
              <Menu.CheckboxItemIndicator>
                <span data-testid="custom-check-ind">T</span>
              </Menu.CheckboxItemIndicator>
            </Menu.CheckboxItem>
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  );
}

describe('Menu', () => {
  it('opens menu via trigger and renders items, group, separator, radio and checkbox items', () => {
    render(<Example />);
    expect(screen.queryByRole('menu')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Actions' }));

    expect(document.querySelector('.custom-positioner')?.className).toContain('z-[var(--ae-z-popover)]');
    expect(document.querySelector('.custom-popup')?.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(document.querySelector('.custom-label')?.textContent).toBe('Operations');
    expect(document.querySelector('.custom-sep')?.className).toContain('bg-border');
    expect(screen.getByRole('menuitem', { name: 'Edit' }).className).toContain('custom-item');
    expect(screen.getByRole('menuitem', { name: 'Delete' }).getAttribute('aria-disabled')).toBe('true');

    const fast = screen.getByRole('menuitemradio', { name: 'Fast' });
    const safe = screen.getByRole('menuitemradio', { name: /Safe/ });
    expect(fast.getAttribute('aria-checked')).toBe('true');
    expect(fast.querySelector('.radio-dot')).not.toBeNull();
    fireEvent.click(safe);
    expect(safe.querySelector('[data-testid="custom-radio-ind"]')).not.toBeNull();

    const notifications = screen.getByRole('menuitemcheckbox', { name: 'Notifications' });
    expect(notifications.getAttribute('aria-checked')).toBe('true');
    expect(notifications.querySelector('.check-ind svg')).not.toBeNull();
    expect(screen.getByTestId('custom-check-ind')).toBeTruthy();

    fireEvent.click(notifications);
    expect(notifications.getAttribute('aria-checked')).toBe('false');
  });

  it('supports callback classNames across styled parts', () => {
    render(
      <Menu.Root open>
        <Menu.Portal>
          <Menu.Positioner className={(s) => (s.open ? 'pos-open' : 'pos-closed')}>
            <Menu.Popup className={(s) => (s.open ? 'pop-open' : 'pop-closed')}>
              <Menu.Group>
                <Menu.GroupLabel className={() => 'lbl-cb'}>Group</Menu.GroupLabel>
                <Menu.Item className={(s) => (s.highlighted ? 'item-hi' : 'item-idle')}>
                  Run
                </Menu.Item>
              </Menu.Group>
              <Menu.Separator className={() => 'sep-cb'} />
              <Menu.RadioGroup defaultValue="a">
                <Menu.RadioItem value="a" className={(s) => (s.checked ? 'r-on' : 'r-off')}>
                  A
                  <Menu.RadioItemIndicator className={(s) => (s.checked ? 'ri-on' : 'ri-off')} />
                </Menu.RadioItem>
              </Menu.RadioGroup>
              <Menu.CheckboxItem defaultChecked className={(s) => (s.checked ? 'c-on' : 'c-off')}>
                Check
                <Menu.CheckboxItemIndicator className={(s) => (s.checked ? 'ci-on' : 'ci-off')} />
              </Menu.CheckboxItem>
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>,
    );
    expect(document.querySelector('.pos-open')?.className).toContain('z-[var(--ae-z-popover)]');
    expect(document.querySelector('.pop-open')?.className).toContain('rounded-xl');
    expect(document.querySelector('.lbl-cb')?.className).toContain('text-ink-muted');
    expect(document.querySelector('.item-idle')?.className).toContain('rounded-lg');
    expect(document.querySelector('.sep-cb')?.className).toContain('bg-border');
    expect(document.querySelector('.r-on')?.className).toContain('rounded-lg');
    expect(document.querySelector('.ri-on')?.className).toContain('bg-accent');
    expect(document.querySelector('.c-on')?.className).toContain('rounded-lg');
    expect(document.querySelector('.ci-on')?.className).toContain('text-accent');
  });

  it('honors explicit and context portal containers and animated overrides', () => {
    const ctxHost = document.createElement('div');
    document.body.appendChild(ctxHost);
    const { unmount } = render(
      <PortalContainerProvider container={ctxHost}>
        <Menu.Root open animated={false}>
          <Menu.Portal>
            <Menu.Positioner>
              <Menu.Popup data-testid="menu-instant">
                <Menu.Item>Item</Menu.Item>
              </Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.Root>
      </PortalContainerProvider>,
    );
    expect(ctxHost.textContent).toContain('Item');
    const instant = screen.getByTestId('menu-instant');
    expect(instant.getAttribute('data-animated')).toBe('false');
    expect(instant.classList.contains('transition-none')).toBe(true);
    unmount();

    const explicitHost = document.createElement('div');
    document.body.appendChild(explicitHost);
    render(
      <Menu.Root open animated={false}>
        <Menu.Portal container={explicitHost}>
          <Menu.Positioner>
            <Menu.Popup animated data-testid="menu-animated">
              <Menu.Item>Explicit</Menu.Item>
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>,
    );
    expect(explicitHost.textContent).toContain('Explicit');
    const animated = screen.getByTestId('menu-animated');
    expect(animated.getAttribute('data-animated')).toBeNull();
    expect(animated.className).toContain('transition-[opacity,scale]');
  });
});
