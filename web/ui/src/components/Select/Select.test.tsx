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
    expect(trigger.className).toContain('trigger-closed');
    expect(trigger.querySelector('.custom-value')).not.toBeNull();

    fireEvent.click(trigger);
    expect(trigger.className).toContain('trigger-open');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
    expect(document.querySelector('.custom-popup')).not.toBeNull();

    const lightItem = screen.getByRole('option', { name: 'Light' });
    expect(lightItem.getAttribute('data-size')).toBe('md');
    expect(screen.getByRole('option', { name: 'Dark' }).getAttribute('data-size')).toBe('sm');

    fireEvent.pointerDown(lightItem);
    fireEvent.pointerUp(lightItem);
    fireEvent.click(lightItem);
    expect(onValueChange).toHaveBeenCalledWith('light', expect.anything());
  });

  it('supports touch size tier and sets data-prevent-screen-swipe="true" by default with override support', () => {
    const { unmount } = render(
      <Select.Root size="touch" defaultValue="one" open>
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
    expect(trigger.getAttribute('data-size')).toBe('touch');
    expect(trigger.className).toContain('h-12');
    expect(trigger.className).toContain('touch-manipulation');
    expect(trigger.className).toContain('[-webkit-tap-highlight-color:transparent]');

    const popup = document.querySelector('.default-swipe-popup');
    expect(popup?.getAttribute('data-prevent-screen-swipe')).toBe('true');

    const item = screen.getByRole('option', { name: 'Living room' });
    expect(item.getAttribute('data-size')).toBe('touch');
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
});
