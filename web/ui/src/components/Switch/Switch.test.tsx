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

  it('supports touch size tier with 48px target on both standalone and labeled switches', () => {
    render(
      <>
        <Switch aria-label="Kiosk lock" size="touch" />
        <Switch label="Touch alerts" size="touch" />
      </>,
    );

    const standalone = screen.getByRole('switch', { name: 'Kiosk lock' });
    expect(standalone.getAttribute('data-size')).toBe('touch');
    expect(standalone.className).toContain('relative');
    expect(standalone.className).toContain('h-8');
    expect(standalone.className).toContain('w-14');
    expect(standalone.className).toContain('before:absolute');
    expect(standalone.className).toContain('before:inset-x-0');
    expect(standalone.className).toContain('before:-inset-y-[9px]');
    expect(standalone.className).toContain("before:content-['']");
    expect(standalone.className).toContain('touch-manipulation');
    expect(standalone.className).toContain('[-webkit-tap-highlight-color:transparent]');
    expect(standalone.querySelector('span')?.className).toContain('size-6.5');
    expect(standalone.querySelector('span')?.className).toContain('data-[checked]:translate-x-6');

    const labeled = screen.getByRole('switch', { name: 'Touch alerts' });
    const label = labeled.closest('label');
    expect(label?.className).toContain('min-h-12');
    expect(label?.className).toContain('touch-manipulation');
    expect(label?.className).toContain('[-webkit-tap-highlight-color:transparent]');
  });
});
