import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Button, type ButtonSize, type ButtonVariant } from './Button';

afterEach(cleanup);

describe('Button', () => {
  it('renders defaults with type="button", primary variant, and md size', () => {
    render(<Button>Save</Button>);
    const button = screen.getByRole('button', { name: 'Save' });
    expect(button.getAttribute('type')).toBe('button');
    expect(button.getAttribute('data-variant')).toBe('primary');
    expect(button.getAttribute('data-size')).toBe('md');
    expect(button.getAttribute('aria-busy')).toBeNull();
    expect(button.getAttribute('data-loading')).toBeNull();
    expect(button.hasAttribute('disabled')).toBe(false);
    expect(button.querySelector('svg')).toBeNull();
  });

  it.each<ButtonVariant>(['primary', 'secondary', 'ghost', 'danger'])(
    'supports variant=%s',
    (variant) => {
      render(<Button variant={variant}>{variant}</Button>);
      const button = screen.getByRole('button', { name: variant });
      expect(button.getAttribute('data-variant')).toBe(variant);
    },
  );

  it.each<ButtonSize>(['sm', 'md'])('supports size=%s', (size) => {
    render(<Button size={size}>{size}</Button>);
    const button = screen.getByRole('button', { name: size });
    expect(button.getAttribute('data-size')).toBe(size);
  });

  it('disables interaction and shows reduced-motion-safe spinner while loading', () => {
    const onClick = vi.fn();
    render(
      <Button loading size="sm" onClick={onClick}>
        Deploying
      </Button>,
    );
    const button = screen.getByRole('button', { name: 'Deploying' });
    expect(button.hasAttribute('disabled')).toBe(true);
    expect(button.getAttribute('aria-busy')).toBe('true');
    expect(button.getAttribute('data-loading')).toBe('true');

    const spinner = button.querySelector('svg');
    expect(spinner).not.toBeNull();
    expect(spinner?.getAttribute('aria-hidden')).toBe('true');
    expect(spinner?.getAttribute('class')).toContain('motion-reduce:animate-none');

    fireEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it('forwards disabled, type, ref, className, and click handler', () => {
    const ref = createRef<HTMLButtonElement>();
    const onClick = vi.fn();
    const { rerender } = render(
      <Button ref={ref} type="submit" className="custom-btn" onClick={onClick}>
        Submit
      </Button>,
    );

    const button = screen.getByRole('button', { name: 'Submit' });
    expect(ref.current).toBe(button);
    expect(button.getAttribute('type')).toBe('submit');
    expect(button.className).toContain('custom-btn');

    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);

    rerender(
      <Button ref={ref} disabled onClick={onClick}>
        Submit
      </Button>,
    );
    expect(button.hasAttribute('disabled')).toBe(true);
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});
