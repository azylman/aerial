import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Button } from './Button';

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
    expect(button.className).toContain('scale]');
  });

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

  it('supports touch size tier with 48px target, touch-manipulation, and tap highlight suppression', () => {
    render(
      <Button size="touch" loading>
        Confirm
      </Button>,
    );
    const button = screen.getByRole('button', { name: 'Confirm' });
    expect(button.getAttribute('data-size')).toBe('touch');
    expect(button.className).toContain('h-12');
    expect(button.className).toContain('px-5');
    expect(button.className).toContain('text-base');
    expect(button.className).toContain('touch-manipulation');
    expect(button.className).toContain('[-webkit-tap-highlight-color:transparent]');
    expect(button.querySelector('svg')?.getAttribute('class')).toContain('size-4.5');
  });

  it('supports xs size and link variant without specular tracking', () => {
    const onPointerMove = vi.fn();
    render(
      <>
        <Button size="xs" loading>
          Tiny
        </Button>
        <Button variant="link" onPointerMove={onPointerMove}>
          View details
        </Button>
        <Button variant="ghost" onPointerMove={onPointerMove}>
          Dismiss
        </Button>
        <Button variant="primary" onPointerMove={onPointerMove}>
          Confirm
        </Button>
      </>,
    );

    const xsBtn = screen.getByRole('button', { name: 'Tiny' });
    expect(xsBtn.getAttribute('data-size')).toBe('xs');
    expect(xsBtn.className).toContain('h-7');
    expect(xsBtn.className).toContain('px-2.5');
    expect(xsBtn.className).toContain('text-xs');
    expect(xsBtn.querySelector('svg')?.getAttribute('class')).toContain('size-3');

    const linkBtn = screen.getByRole('button', { name: 'View details' });
    expect(linkBtn.getAttribute('data-variant')).toBe('link');
    expect(linkBtn.className).toContain('h-auto');
    expect(linkBtn.className).toContain('px-0');
    expect(linkBtn.className).toContain('border-transparent');
    expect(linkBtn.className).toContain('rounded-sm');
    expect(linkBtn.className).toContain('underline');
    expect(linkBtn.className).not.toContain('ae-glass-specular');
    expect(linkBtn.className).not.toContain('h-9');
    expect(linkBtn.className).not.toContain('rounded-full');

    fireEvent.pointerMove(linkBtn, { clientX: 10, clientY: 10 });
    expect(linkBtn.style.getPropertyValue('--ae-mx')).toBe('');

    const ghostBtn = screen.getByRole('button', { name: 'Dismiss' });
    fireEvent.pointerMove(ghostBtn, { clientX: 10, clientY: 10 });
    expect(ghostBtn.style.getPropertyValue('--ae-mx')).toBe('');

    const primaryBtn = screen.getByRole('button', { name: 'Confirm' });
    fireEvent.pointerMove(primaryBtn, { clientX: 10, clientY: 10 });
    expect(primaryBtn.style.getPropertyValue('--ae-mx')).not.toBe('');
    expect(onPointerMove).toHaveBeenCalledTimes(3);
  });

  it('supports touchTarget expanded 48px hit area without specular ::after collision', () => {
    const onPointerMove = vi.fn();
    render(
      <Button size="sm" variant="primary" touchTarget onPointerMove={onPointerMove}>
        Tap me
      </Button>,
    );
    const button = screen.getByRole('button', { name: 'Tap me' });
    expect(button.getAttribute('data-touch-target')).toBe('true');
    expect(button.className).not.toContain('ae-glass-specular');

    fireEvent.pointerMove(button, { clientX: 12, clientY: 12 });
    expect(button.style.getPropertyValue('--ae-mx')).toBe('');
    expect(onPointerMove).toHaveBeenCalledTimes(1);
  });

  it('supports iconOnly square sizing with data-icon-only and aria-label forwarding', () => {
    const onClick = vi.fn();
    render(
      <>
        <Button iconOnly variant="ghost" size="xs" aria-label="Mini action">
          <span aria-hidden="true">×</span>
        </Button>
        <Button iconOnly variant="secondary" size="sm" aria-label="Refresh" onClick={onClick}>
          <span aria-hidden="true">↻</span>
        </Button>
        <Button iconOnly variant="danger" size="md" aria-label="Delete" loading>
          <span aria-hidden="true">!</span>
        </Button>
        <Button iconOnly variant="ghost" size="touch" touchTarget aria-label="Menu">
          <span aria-hidden="true">≡</span>
        </Button>
      </>,
    );

    const xsBtn = screen.getByRole('button', { name: 'Mini action' });
    expect(xsBtn.getAttribute('data-icon-only')).toBe('true');
    expect(xsBtn.className).toContain('size-6');
    expect(xsBtn.className).toContain('p-0');
    expect(xsBtn.className).not.toContain('h-7');

    const smBtn = screen.getByRole('button', { name: 'Refresh' });
    expect(smBtn.getAttribute('data-icon-only')).toBe('true');
    expect(smBtn.getAttribute('data-variant')).toBe('secondary');
    expect(smBtn.getAttribute('data-size')).toBe('sm');
    expect(smBtn.className).toContain('size-8');
    expect(smBtn.className).toContain('p-0');
    fireEvent.click(smBtn);
    expect(onClick).toHaveBeenCalledTimes(1);

    const mdBtn = screen.getByRole('button', { name: 'Delete' });
    expect(mdBtn.getAttribute('data-icon-only')).toBe('true');
    expect(mdBtn.getAttribute('data-loading')).toBe('true');
    expect(mdBtn.className).toContain('size-9');
    expect(mdBtn.className).toContain('p-0');

    const touchBtn = screen.getByRole('button', { name: 'Menu' });
    expect(touchBtn.getAttribute('data-icon-only')).toBe('true');
    expect(touchBtn.getAttribute('data-touch-target')).toBe('true');
    expect(touchBtn.className).toContain('size-12');
    expect(touchBtn.className).toContain('p-0');
  });
});
