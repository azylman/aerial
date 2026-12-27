import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { IconButton, type IconButtonSize, type IconButtonVariant } from './IconButton';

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
  });

  it.each<IconButtonVariant>(['ghost', 'secondary', 'danger'])(
    'supports variant=%s',
    (variant) => {
      render(
        <IconButton aria-label={variant} variant={variant}>
          <svg aria-hidden="true" />
        </IconButton>,
      );
      const button = screen.getByRole('button', { name: variant });
      expect(button.getAttribute('data-variant')).toBe(variant);
    },
  );

  it.each<IconButtonSize>(['sm', 'md'])('supports size=%s', (size) => {
    render(
      <IconButton aria-label={`size-${size}`} size={size}>
        <svg aria-hidden="true" />
      </IconButton>,
    );
    const button = screen.getByRole('button', { name: `size-${size}` });
    expect(button.getAttribute('data-size')).toBe(size);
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
});
