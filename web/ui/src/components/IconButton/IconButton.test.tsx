import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { IconButton } from './IconButton';

afterEach(cleanup);

describe('IconButton', () => {
  it('renders defaults with required aria-label, type="button", ghost variant, and md size', () => {
    render(
      <IconButton aria-label="Close panel">
        <svg aria-hidden="true" />
      </IconButton>,
    );
    const button = screen.getByRole('button', { name: 'Close panel' });
    expect(button.getAttribute('type')).toBe('button');
    expect(button.getAttribute('data-variant')).toBe('ghost');
    expect(button.getAttribute('data-size')).toBe('md');
    expect(button.className).toContain('translate]');
    expect(button.className).not.toContain('transform]');
    expect(button.className).toContain('active:translate-y-[0.5px]');
  });

  it('forwards ref, className, disabled, and click events', () => {
    const ref = createRef<HTMLButtonElement>();
    const onClick = vi.fn();
    render(
      <IconButton
        ref={ref}
        aria-label="Delete item"
        variant="danger"
        size="sm"
        className="extra-icon-btn"
        onClick={onClick}
      >
        <svg aria-hidden="true" />
      </IconButton>,
    );

    const button = screen.getByRole('button', { name: 'Delete item' });
    expect(ref.current).toBe(button);
    expect(button.className).toContain('extra-icon-btn');

    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('supports Base UI focusableWhenDisabled, render prop, and function className', () => {
    const onClick = vi.fn();
    render(
      <>
        <IconButton
          aria-label="Disabled action"
          disabled
          focusableWhenDisabled
          className={(state) => (state.disabled ? 'fn-disabled' : 'fn-enabled')}
          onClick={onClick}
        >
          <svg aria-hidden="true" />
        </IconButton>
        <IconButton aria-label="External link" nativeButton={false} render={<a href="/help" />}>
          <svg aria-hidden="true" />
        </IconButton>
      </>,
    );

    const disabledBtn = screen.getByRole('button', { name: 'Disabled action' });
    expect(disabledBtn.hasAttribute('disabled')).toBe(false);
    expect(disabledBtn.getAttribute('aria-disabled')).toBe('true');
    expect(disabledBtn.hasAttribute('data-disabled')).toBe(true);
    expect(disabledBtn.className).toContain('fn-disabled');
    fireEvent.click(disabledBtn);
    expect(onClick).not.toHaveBeenCalled();

    const linkBtn = screen.getByRole('button', { name: 'External link' });
    expect(linkBtn.tagName).toBe('A');
    expect(linkBtn.getAttribute('href')).toBe('/help');
    expect(linkBtn.getAttribute('type')).toBeNull();
  });

  it('supports touch size tier with 48px target, touch-manipulation, and tap highlight suppression', () => {
    render(
      <IconButton aria-label="Touch action" size="touch" variant="secondary">
        <svg aria-hidden="true" />
      </IconButton>,
    );
    const button = screen.getByRole('button', { name: 'Touch action' });
    expect(button.getAttribute('data-size')).toBe('touch');
    expect(button.className).toContain('size-12');
    expect(button.className).toContain('touch-manipulation');
    expect(button.className).toContain('[-webkit-tap-highlight-color:transparent]');
  });
});
