import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { AppHeader } from './AppHeader';

afterEach(cleanup);

describe('AppHeader', () => {
  it('renders a sticky bar header landmark by default with --ae-* tokens and forwards ref', () => {
    const ref = createRef<HTMLElement>();
    render(
      <AppHeader ref={ref} className="custom-header">
        <span>Aerial</span>
      </AppHeader>,
    );

    const header = screen.getByRole('banner');
    expect(ref.current).toBe(header);
    expect(header.tagName).toBe('HEADER');
    expect(header.getAttribute('data-slot')).toBe('app-header');
    expect(header.getAttribute('data-variant')).toBe('bar');
    expect(header.getAttribute('data-sticky')).toBe('true');
    expect(header.getAttribute('data-max-width')).toBe('full');
    expect(header.getAttribute('data-blur')).toBe('true');
    expect(header.className).toContain('sticky');
    expect(header.className).toContain('top-0');
    expect(header.className).toContain('z-[var(--ae-z-header)]');
    expect(header.className).toContain('border-[var(--ae-border)]');
    expect(header.className).toContain('backdrop-blur-md');
    expect(header.className).toContain('custom-header');

    const inner = header.querySelector('[data-slot="app-header-inner"]');
    expect(inner?.className).toContain('max-w-full');
    expect(inner?.textContent).toBe('Aerial');
  });

  it('constrains the inner container on bar variant when maxWidth is set', () => {
    render(
      <AppHeader maxWidth="xl" sticky={false} blur={false}>
        <span>Content</span>
      </AppHeader>,
    );

    const header = screen.getByRole('banner');
    expect(header.getAttribute('data-sticky')).toBeNull();
    expect(header.getAttribute('data-blur')).toBeNull();
    expect(header.getAttribute('data-max-width')).toBe('xl');
    expect(header.className).not.toContain('sticky');
    expect(header.className).not.toContain('backdrop-blur-md');
    expect(header.className).not.toContain('max-w-7xl');

    const inner = header.querySelector('[data-slot="app-header-inner"]');
    expect(inner?.className).toContain('max-w-7xl');
  });

  it('renders floating variant with outer maxWidth constraint and top offset when sticky', () => {
    render(
      <AppHeader variant="floating" maxWidth="lg">
        <span>Floating</span>
      </AppHeader>,
    );

    const header = screen.getByRole('banner');
    expect(header.getAttribute('data-variant')).toBe('floating');
    expect(header.getAttribute('data-blur')).toBe('true');
    expect(header.className).toContain('top-3');
    expect(header.className).toContain('max-w-6xl');
    expect(header.className).toContain('rounded-xl');
    expect(header.className).toContain('border-[var(--ae-glass-toolbar-border)]');
    expect(header.className).toContain('backdrop-blur-[24px]');

    const inner = header.querySelector('[data-slot="app-header-inner"]');
    expect(inner?.className).not.toContain('max-w-6xl');
  });

  it('disables blur by default on transparent variant and allows opting in', () => {
    const { rerender } = render(
      <AppHeader variant="transparent" maxWidth="sm">
        <span>Top</span>
      </AppHeader>,
    );

    const header = screen.getByRole('banner');
    expect(header.getAttribute('data-variant')).toBe('transparent');
    expect(header.getAttribute('data-blur')).toBeNull();
    expect(header.className).toContain('bg-transparent');
    expect(header.className).toContain('max-w-2xl');
    expect(header.className).not.toContain('backdrop-blur-md');

    rerender(
      <AppHeader variant="transparent" maxWidth="md" blur>
        <span>Top</span>
      </AppHeader>,
    );
    expect(header.getAttribute('data-blur')).toBe('true');
    expect(header.className).toContain('max-w-4xl');
    expect(header.className).toContain('backdrop-blur-md');
  });
});
