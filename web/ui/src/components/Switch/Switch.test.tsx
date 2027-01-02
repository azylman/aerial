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
    expect(toggle.className).not.toContain('duration-150');
    expect(toggle.className).toContain('motion-reduce:transition-none');
    expect(toggle.className).toContain('[[data-motion=reduced]_&]:transition-none');
    const label = toggle.closest('label');
    expect(label?.className).toContain('pointer-coarse:min-h-11');
    const thumb = toggle.querySelector('span');
    expect(thumb?.className).not.toContain('duration-250');
    expect(thumb?.className).toContain('bg-[var(--ae-control-thumb-bg)]');
    expect(thumb?.className).toContain('data-[checked]:bg-[var(--ae-control-thumb-checked-bg)]');
    expect(thumb?.className).toContain('motion-reduce:transition-none');
    expect(thumb?.className).toContain('[[data-motion=reduced]_&]:transition-none');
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
    expect(toggle.className).toContain('pointer-coarse:after:min-h-11');
    expect(toggle.className).toContain('pointer-coarse:after:min-w-11');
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

  it('supports touchTarget with 48px hit area on both standalone and labeled switches', () => {
    render(
      <>
        <Switch aria-label="Kiosk lock" size="md" touchTarget />
        <Switch label="Touch alerts" size="md" touchTarget />
      </>,
    );

    const standalone = screen.getByRole('switch', { name: 'Kiosk lock' });
    expect(standalone.getAttribute('data-size')).toBe('md');
    expect(standalone.getAttribute('data-touch-target')).toBe('true');
    expect(standalone.className).toContain('relative');
    expect(standalone.className).toContain('after:min-h-12');
    expect(standalone.className).toContain('after:min-w-12');
    expect(standalone.className).toContain('touch-manipulation');
    expect(standalone.className).toContain('[-webkit-tap-highlight-color:transparent]');

    const labeled = screen.getByRole('switch', { name: 'Touch alerts' });
    expect(labeled.getAttribute('data-touch-target')).toBe('true');
    const label = labeled.closest('label');
    expect(label?.className).toContain('min-h-12');
    expect(label?.className).toContain('touch-manipulation');
    expect(label?.className).toContain('[-webkit-tap-highlight-color:transparent]');
  });
});
