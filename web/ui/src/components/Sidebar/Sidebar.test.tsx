import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Sidebar } from './Sidebar';

afterEach(cleanup);

describe('Sidebar', () => {
  it('renders a sticky left md aside landmark by default with --ae-* tokens and forwards ref', () => {
    const ref = createRef<HTMLElement>();
    render(
      <Sidebar ref={ref} aria-label="Navigation" className="custom-sidebar">
        <nav>Links</nav>
      </Sidebar>,
    );

    const aside = screen.getByRole('complementary', { name: 'Navigation' });
    expect(ref.current).toBe(aside);
    expect(aside.tagName).toBe('ASIDE');
    expect(aside.getAttribute('data-slot')).toBe('sidebar');
    expect(aside.getAttribute('data-side')).toBe('left');
    expect(aside.getAttribute('data-width')).toBe('md');
    expect(aside.getAttribute('data-collapsed')).toBe('false');
    expect(aside.getAttribute('data-sticky')).toBe('true');
    expect(aside.className).toContain('sticky');
    expect(aside.className).toContain('top-[var(--ae-sidebar-offset,0px)]');
    expect(aside.className).toContain('h-[calc(100dvh-var(--ae-sidebar-offset,0px))]');
    expect(aside.className).toContain('z-[var(--ae-z-sticky)]');
    expect(aside.className).toContain('border-r');
    expect(aside.className).toContain('bg-[var(--ae-glass-card)]');
    expect(aside.className).toContain('motion-reduce:transition-none');
    expect(aside.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(aside.className).toContain('w-64');
    expect(aside.className).toContain('custom-sidebar');
  });

  it('supports right side, width presets, collapsed state, and non-sticky mode', () => {
    const { rerender } = render(
      <Sidebar aria-label="Inspector" side="right" width="lg" sticky={false}>
        Details
      </Sidebar>,
    );

    const aside = screen.getByRole('complementary', { name: 'Inspector' });
    expect(aside.getAttribute('data-side')).toBe('right');
    expect(aside.getAttribute('data-width')).toBe('lg');
    expect(aside.getAttribute('data-sticky')).toBeNull();
    expect(aside.className).toContain('border-l');
    expect(aside.className).toContain('w-72');
    expect(aside.className).not.toContain('sticky');

    rerender(
      <Sidebar aria-label="Inspector" side="left" width="sm">
        Small
      </Sidebar>,
    );
    expect(aside.className).toContain('w-56');

    rerender(
      <Sidebar aria-label="Inspector" side="left" width="lg" collapsed>
        Rail
      </Sidebar>,
    );
    expect(aside.getAttribute('data-collapsed')).toBe('true');
    expect(aside.className).toContain('w-16');
    expect(aside.className).not.toContain('w-72');
  });
});
