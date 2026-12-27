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
              <Select.Item value="system" disabled>
                System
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
    expect(screen.getByRole('option', { name: 'System' }).hasAttribute('data-disabled')).toBe(true);

    fireEvent.pointerDown(lightItem);
    fireEvent.pointerUp(lightItem);
    fireEvent.click(lightItem);
    expect(onValueChange).toHaveBeenCalledWith('light', expect.anything());
  });
});
