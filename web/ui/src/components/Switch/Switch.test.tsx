import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Switch } from './Switch';

afterEach(cleanup);

describe('Switch', () => {
  it('renders label, default md size, and merges string className', () => {
    render(<Switch label="Enable alerts" className="custom-switch" />);
    const toggle = screen.getByRole('switch', { name: 'Enable alerts' });
    expect(toggle.getAttribute('data-size')).toBe('md');
    expect(toggle.className).toContain('custom-switch');
  });

  it('supports sm size and state-callback className without label', () => {
    render(
      <Switch
        aria-label="Quiet mode"
        size="sm"
        checked
        className={(state) => (state.checked ? 'is-on' : 'is-off')}
      />,
    );

    const toggle = screen.getByRole('switch', { name: 'Quiet mode' });
    expect(toggle.getAttribute('data-size')).toBe('sm');
    expect(toggle.className).toContain('is-on');
  });

  it('ignores clicks when disabled and dims switch and label text without nested opacity', () => {
    const onCheckedChange = vi.fn();
    render(<Switch label="Locked option" disabled onCheckedChange={onCheckedChange} />);
    const toggle = screen.getByRole('switch', { name: 'Locked option' });
    const label = toggle.closest('label');
    expect(toggle.hasAttribute('data-disabled')).toBe(true);
    expect(label?.hasAttribute('data-disabled')).toBe(true);
    expect(label?.className).not.toContain('opacity-50');
    expect(screen.getByText('Locked option').className).toContain('opacity-50');

    fireEvent.click(toggle);
    expect(onCheckedChange).not.toHaveBeenCalled();
  });
});
