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

  it('supports sm and md sizes and disables specular tracking on ghost variant', () => {
    const onPointerMove = vi.fn();
    render(
      <>
        <Button size="sm" loading>
          Tiny
        </Button>
        <Button variant="ghost" onPointerMove={onPointerMove}>
          Dismiss
        </Button>
        <Button variant="primary" onPointerMove={onPointerMove}>
          Confirm
        </Button>
      </>,
    );

    const smBtn = screen.getByRole('button', { name: 'Tiny' });
    expect(smBtn.getAttribute('data-size')).toBe('sm');
    expect(smBtn.className).toContain('h-8');
    expect(smBtn.className).toContain('px-3');
    expect(smBtn.className).toContain('text-xs');
    const smSpinner = smBtn.querySelector('[data-size="sm"]');
    expect(smSpinner).not.toBeNull();
    expect(smSpinner?.getAttribute('aria-hidden')).toBe('true');
    expect(smSpinner?.className).toContain('size-4');

    const ghostBtn = screen.getByRole('button', { name: 'Dismiss' });
    fireEvent.pointerMove(ghostBtn, { clientX: 10, clientY: 10 });
    expect(ghostBtn.style.getPropertyValue('--ae-mx')).toBe('');

    const primaryBtn = screen.getByRole('button', { name: 'Confirm' });
    fireEvent.pointerMove(primaryBtn, { clientX: 10, clientY: 10 });
    expect(primaryBtn.style.getPropertyValue('--ae-mx')).not.toBe('');
    expect(onPointerMove).toHaveBeenCalledTimes(2);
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
        <Button iconOnly variant="secondary" size="sm" aria-label="Refresh" onClick={onClick}>
          <span aria-hidden="true">↻</span>
        </Button>
        <Button iconOnly variant="danger" size="md" aria-label="Delete" loading>
          <span aria-hidden="true">!</span>
        </Button>
        <Button iconOnly variant="ghost" size="md" touchTarget aria-label="Menu">
          <span aria-hidden="true">≡</span>
        </Button>
      </>,
    );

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
    expect(touchBtn.className).toContain('size-9');
    expect(touchBtn.className).toContain('p-0');
  });

  it('includes disabled and reduced-motion scale guards on scaling variants', () => {
    render(
      <>
        <Button variant="primary">Primary</Button>
        <Button variant="secondary">Secondary</Button>
        <Button variant="danger">Danger</Button>
      </>,
    );

    for (const name of ['Primary', 'Secondary', 'Danger']) {
      const btn = screen.getByRole('button', { name });
      expect(btn.className).toContain('data-[disabled]:hover:scale-100');
      expect(btn.className).toContain('data-[disabled]:active:scale-100');
      expect(btn.className).toContain('motion-reduce:hover:scale-100');
      expect(btn.className).toContain('motion-reduce:active:scale-100');
      expect(btn.className).toContain('[[data-motion=reduced]_&]:hover:scale-100');
      expect(btn.className).toContain('[[data-motion=reduced]_&]:active:scale-100');
      expect(btn.className).toContain('[[data-motion=reduced]_&]:transition-none');
    }
  });
});
