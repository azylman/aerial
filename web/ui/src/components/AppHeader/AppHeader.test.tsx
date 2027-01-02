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
    expect(header.getAttribute('data-sticky')).toBe('true');
    expect(header.getAttribute('data-max-width')).toBe('full');
    expect(header.className).toContain('sticky');
    expect(header.className).toContain('top-0');
    expect(header.className).toContain('z-[var(--ae-z-header)]');
    expect(header.className).toContain('safe-pt');
    expect(header.className).toContain('border-border');
    expect(header.className).toContain('bg-[var(--ae-glass-card)]');
    expect(header.className).toContain('text-ink');
    expect(header.className).toContain('custom-header');

    const inner = header.querySelector('[data-slot="app-header-inner"]');
    expect(inner?.className).toContain('min-h-14');
    expect(inner?.className).toContain('safe-px-4');
    expect(inner?.className).toContain('max-w-full');
    expect(inner?.textContent).toBe('Aerial');
  });

  it('constrains the inner container when maxWidth="default" and allows non-sticky', () => {
    render(
      <AppHeader maxWidth="default" sticky={false}>
        <span>Content</span>
      </AppHeader>,
    );

    const header = screen.getByRole('banner');
    expect(header.getAttribute('data-sticky')).toBeNull();
    expect(header.getAttribute('data-max-width')).toBe('default');
    expect(header.className).not.toContain('sticky');
    expect(header.className).not.toContain('safe-pt');
    expect(header.className).toContain('backdrop-blur-md');
    expect(header.className).not.toContain('max-w-7xl');

    const inner = header.querySelector('[data-slot="app-header-inner"]');
    expect(inner?.className).toContain('px-4');
    expect(inner?.className).not.toContain('safe-px-4');
    expect(inner?.className).toContain('max-w-7xl');
  });
});
