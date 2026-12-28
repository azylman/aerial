import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Button, type ButtonVariant } from './Button';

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

  it('renders matte solid accent styling with subtle 1px border on primary variant', () => {
    render(<Button>Deploy</Button>);
    const button = screen.getByRole('button', { name: 'Deploy' });
    expect(button.className).toContain('bg-[var(--ae-accent-solid)]');
    expect(button.className).toContain('hover:bg-[var(--ae-accent-solid-hover)]');
    expect(button.className).toContain('text-[var(--ae-accent-fg)]');
    expect(button.className).toContain('border-black/10');
    expect(button.className).toContain('dark:border-white/15');
    expect(button.className).not.toContain('bg-gradient');
  });

  it.each<ButtonVariant>(['primary', 'secondary', 'ghost', 'danger'])(
    'renders variant=%s with expected data attribute',
    (variant) => {
      render(<Button variant={variant}>{variant}</Button>);
      const button = screen.getByRole('button', { name: variant });
      expect(button.getAttribute('data-variant')).toBe(variant);
    },
  );

  it('keeps focus while disabling interaction and showing spinner while loading', () => {
    const onClick = vi.fn();
    render(
      <Button loading size="sm" onClick={onClick}>
        Deploying
      </Button>,
    );
    const button = screen.getByRole('button', { name: 'Deploying' });
    expect(button.hasAttribute('disabled')).toBe(false);
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.hasAttribute('data-disabled')).toBe(true);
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
    expect(button.hasAttribute('data-disabled')).toBe(true);
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('supports Base UI render prop, focusableWhenDisabled override, and function className', () => {
    render(
      <>
        <Button
          nativeButton={false}
          render={<a href="/docs" />}
          className={(state) => (state.disabled ? 'is-disabled' : 'is-enabled')}
        >
          Read docs
        </Button>
        <Button loading focusableWhenDisabled={false}>
          Saving
        </Button>
      </>,
    );

    const linkButton = screen.getByRole('button', { name: 'Read docs' });
    expect(linkButton.tagName).toBe('A');
    expect(linkButton.getAttribute('href')).toBe('/docs');
    expect(linkButton.getAttribute('type')).toBeNull();
    expect(linkButton.className).toContain('is-enabled');

    const nonFocusableLoading = screen.getByRole('button', { name: 'Saving' });
    expect(nonFocusableLoading.hasAttribute('disabled')).toBe(true);
  });
});
