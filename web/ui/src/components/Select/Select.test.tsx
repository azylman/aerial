import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Select } from './Select';

afterEach(cleanup);

describe('Select', () => {
  it('opens popup, inherits size from root, selects item, and supports className pass-through', () => {
    const onValueChange = vi.fn();
    render(
      <Select.Root size="sm" defaultValue="dark" onValueChange={onValueChange}>
        <Select.Trigger
          aria-label="Theme"
          className={(state) => (state.open ? 'trigger-open' : 'trigger-closed')}
        >
          <Select.Value className="custom-value" />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner className="custom-positioner">
            <Select.Popup className="custom-popup">
              <Select.Item value="dark" className="custom-item">
                Dark
              </Select.Item>
              <Select.Item value="light" size="md">
                Light
              </Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>,
    );

    const trigger = screen.getByRole('combobox', { name: 'Theme' });
    expect(trigger.getAttribute('data-size')).toBe('sm');
    expect(trigger.className).toContain('min-w-32');
    expect(trigger.className).not.toContain('min-w-[8rem]');
    expect(trigger.className).not.toContain('duration-150');
    expect(trigger.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(trigger.className).toContain('focus-visible:border-accent');
    expect(trigger.className).toContain('focus-visible:ring-accent-ring');
    expect(trigger.className).not.toContain('focus-visible:ring-offset-canvas');
    expect(trigger.className).toContain('trigger-closed');
    expect(trigger.querySelector('.custom-value')).not.toBeNull();
    expect(trigger.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('chevron-down');

    fireEvent.click(trigger);
    expect(trigger.className).toContain('trigger-open');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
    expect(document.querySelector('.custom-popup')).not.toBeNull();

    const darkItem = screen.getByRole('option', { name: 'Dark' });
    const darkCheck = darkItem.querySelector('svg[data-slot="icon"]');
    expect(darkCheck?.getAttribute('data-name')).toBe('check');

    const lightItem = screen.getByRole('option', { name: 'Light' });
    expect(lightItem.getAttribute('data-size')).toBe('md');
    expect(darkItem.getAttribute('data-size')).toBe('sm');

    fireEvent.pointerDown(lightItem);
    fireEvent.pointerUp(lightItem);
    fireEvent.click(lightItem);
    expect(onValueChange).toHaveBeenCalledWith('light', expect.anything());
  });

  it('supports touchTarget and sets data-prevent-screen-swipe="true" by default with override support', () => {
    const { unmount } = render(
      <Select.Root size="md" touchTarget defaultValue="one" open>
        <Select.Trigger aria-label="Room">
          <Select.Value />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner>
            <Select.Popup className="default-swipe-popup">
              <Select.Item value="one">Living room</Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>,
    );

    const trigger = screen.getByRole('combobox', { name: 'Room' });
    expect(trigger.getAttribute('data-size')).toBe('md');
    expect(trigger.getAttribute('data-touch-target')).toBe('true');
    expect(trigger.className).toContain('min-h-12');
    expect(trigger.className).toContain('touch-manipulation');
    expect(trigger.className).toContain('[-webkit-tap-highlight-color:transparent]');

    const popup = document.querySelector('.default-swipe-popup');
    expect(popup?.getAttribute('data-prevent-screen-swipe')).toBe('true');

    const item = screen.getByRole('option', { name: 'Living room' });
    expect(item.getAttribute('data-size')).toBe('md');
    expect(item.getAttribute('data-touch-target')).toBe('true');
    expect(item.className).toContain('min-h-12');
    expect(item.className).toContain('touch-manipulation');
    expect(item.className).toContain('[-webkit-tap-highlight-color:transparent]');

    unmount();

    render(
      <Select.Root defaultValue="one" open>
        <Select.Trigger aria-label="Room override">
          <Select.Value />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner>
            <Select.Popup className="override-swipe-popup" data-prevent-screen-swipe="false">
              <Select.Item value="one">Kitchen</Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>,
    );

    expect(
      document.querySelector('.override-swipe-popup')?.getAttribute('data-prevent-screen-swipe'),
    ).toBe('false');
  });

  it('applies transitions by default on popup', () => {
    render(
      <Select.Root defaultValue="one" open>
        <Select.Trigger aria-label="Default select">
          <Select.Value />
        </Select.Trigger>
        <Select.Portal>
          <Select.Positioner disableAnchorTracking>
            <Select.Popup data-testid="select-default">
              <Select.Item value="one">One</Select.Item>
            </Select.Popup>
          </Select.Positioner>
        </Select.Portal>
      </Select.Root>,
    );
    const defaultPopup = screen.getByTestId('select-default');
    expect(defaultPopup.className).toContain('backdrop-blur-md');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).not.toContain('duration-150');
    expect(defaultPopup.className).toContain('ease-out');
    expect(defaultPopup.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
    expect(screen.getByRole('option', { name: 'One' }).className).toContain(
      '[[data-motion=reduced]_&]:transition-none',
    );
  });
});
