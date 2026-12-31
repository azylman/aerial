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
    expect(button.className).toContain('scale]');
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
    expect(button.className).toContain('ae-glass-specular');
  });

  it('supports xs size and touchTarget hit area without colliding with specular pseudo-elements', () => {
    const onPointerMove = vi.fn();
    render(
      <>
        <IconButton aria-label="Close chip" size="xs" touchTarget variant="ghost">
          <svg aria-hidden="true" />
        </IconButton>
        <IconButton
          aria-label="Touch secondary"
          size="xs"
          touchTarget
          variant="secondary"
          onPointerMove={onPointerMove}
        >
          <svg aria-hidden="true" />
        </IconButton>
        <IconButton
          aria-label="Specular secondary"
          size="sm"
          variant="secondary"
          onPointerMove={onPointerMove}
        >
          <svg aria-hidden="true" />
        </IconButton>
      </>,
    );

    const ghostBtn = screen.getByRole('button', { name: 'Close chip' });
    expect(ghostBtn.getAttribute('data-size')).toBe('xs');
    expect(ghostBtn.getAttribute('data-touch-target')).toBe('true');
    expect(ghostBtn.className).toContain('size-6');
    expect(ghostBtn.className).toContain('after:min-h-12');
    expect(ghostBtn.className).toContain('after:min-w-12');
    expect(ghostBtn.className).toContain('touch-manipulation');

    const touchSecondary = screen.getByRole('button', { name: 'Touch secondary' });
    expect(touchSecondary.getAttribute('data-touch-target')).toBe('true');
    expect(touchSecondary.className).toContain('overflow-visible');
    expect(touchSecondary.className).not.toContain('ae-glass-specular');
    fireEvent.pointerMove(touchSecondary, { clientX: 8, clientY: 8 });
    expect(touchSecondary.style.getPropertyValue('--ae-mx')).toBe('');

    const specularSecondary = screen.getByRole('button', { name: 'Specular secondary' });
    expect(specularSecondary.getAttribute('data-touch-target')).toBeNull();
    expect(specularSecondary.className).toContain('ae-glass-specular');
    fireEvent.pointerMove(specularSecondary, { clientX: 8, clientY: 8 });
    expect(specularSecondary.style.getPropertyValue('--ae-mx')).not.toBe('');
    expect(onPointerMove).toHaveBeenCalledTimes(2);
  });
});
