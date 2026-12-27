import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Switch } from './Switch';

afterEach(cleanup);

describe('Switch', () => {
  it('toggles uncontrolled state with label and supports md default size', () => {
    render(<Switch label="Enable alerts" className="custom-switch" />);
    const toggle = screen.getByRole('switch', { name: 'Enable alerts' });
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    expect(toggle.getAttribute('data-size')).toBe('md');
    expect(toggle.className).toContain('custom-switch');

    fireEvent.click(toggle);
    expect(toggle.getAttribute('aria-checked')).toBe('true');
    expect(toggle.hasAttribute('data-checked')).toBe(true);
  });

  it('supports controlled checked, onCheckedChange, sm size, and function className without label', () => {
    const onCheckedChange = vi.fn();
    render(
      <Switch
        aria-label="Quiet mode"
        size="sm"
        checked
        onCheckedChange={onCheckedChange}
        className={(state) => (state.checked ? 'is-on' : 'is-off')}
      />,
    );

    const toggle = screen.getByRole('switch', { name: 'Quiet mode' });
    expect(toggle.getAttribute('data-size')).toBe('sm');
    expect(toggle.getAttribute('aria-checked')).toBe('true');
    expect(toggle.className).toContain('is-on');

    fireEvent.click(toggle);
    expect(onCheckedChange).toHaveBeenCalledWith(false, expect.anything());
  });

  it('ignores clicks when disabled and marks wrapper data-disabled', () => {
    const onCheckedChange = vi.fn();
    render(<Switch label="Locked option" disabled onCheckedChange={onCheckedChange} />);
    const toggle = screen.getByRole('switch', { name: 'Locked option' });
    expect(toggle.hasAttribute('data-disabled')).toBe(true);
    expect(toggle.closest('label')?.hasAttribute('data-disabled')).toBe(true);

    fireEvent.click(toggle);
    expect(onCheckedChange).not.toHaveBeenCalled();
  });
});
