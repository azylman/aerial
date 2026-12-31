import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Icon, ICON_NAMES } from './Icon';

afterEach(cleanup);

describe('Icon', () => {
  it('renders a decorative 24x24 currentColor stroke icon by default and forwards ref', () => {
    const ref = createRef<SVGSVGElement>();
    render(<Icon ref={ref} name="search" className="custom-icon" />);

    const svg = ref.current;
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('data-slot')).toBe('icon');
    expect(svg?.getAttribute('data-name')).toBe('search');
    expect(svg?.getAttribute('width')).toBe('16');
    expect(svg?.getAttribute('height')).toBe('16');
    expect(svg?.getAttribute('viewBox')).toBe('0 0 24 24');
    expect(svg?.getAttribute('fill')).toBe('none');
    expect(svg?.getAttribute('stroke')).toBe('currentColor');
    expect(svg?.getAttribute('stroke-width')).toBe('2');
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(svg?.getAttribute('role')).toBeNull();
    expect(svg?.getAttribute('aria-label')).toBeNull();
    expect(svg?.getAttribute('focusable')).toBe('false');
    expect(svg?.classList.contains('shrink-0')).toBe(true);
    expect(svg?.classList.contains('custom-icon')).toBe(true);
    expect(svg?.querySelector('path')?.getAttribute('d')).toBeTruthy();
  });

  it('renders an accessible img landmark when label is provided', () => {
    render(<Icon name="warning" size={20} label="Warning status" strokeWidth={1.75} />);

    const svg = screen.getByRole('img', { name: 'Warning status' });
    expect(svg.getAttribute('width')).toBe('20');
    expect(svg.getAttribute('height')).toBe('20');
    expect(svg.getAttribute('stroke-width')).toBe('1.75');
    expect(svg.getAttribute('aria-hidden')).toBeNull();
  });

  it('treats empty label as decorative', () => {
    render(<Icon name="check" label="" data-testid="empty-label" />);

    const svg = screen.getByTestId('empty-label');
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('role')).toBeNull();
    expect(svg.getAttribute('aria-label')).toBeNull();
  });

  it('fills solid glyphs instead of stroking', () => {
    render(<Icon name="dot" size={10} data-testid="dot-icon" />);

    const svg = screen.getByTestId('dot-icon');
    expect(svg.getAttribute('fill')).toBe('currentColor');
    expect(svg.getAttribute('stroke')).toBe('none');
  });

  it('exposes a frozen sorted registry covering console and shared UI chrome icons', () => {
    expect(Object.isFrozen(ICON_NAMES)).toBe(true);
    expect(ICON_NAMES).toEqual([...ICON_NAMES].sort());

    const required = [
      'alert',
      'arrow-down',
      'arrow-left',
      'arrow-right',
      'arrow-up',
      'chat',
      'check',
      'check-circle',
      'chevron-down',
      'chevron-left',
      'chevron-right',
      'chevron-up',
      'clock',
      'copy',
      'external',
      'external-link',
      'info',
      'menu',
      'refresh',
      'search',
      'settings',
      'shield',
      'sync',
      'terminal',
      'warning',
      'x',
      'x-circle',
    ];
    for (const name of required) {
      expect(ICON_NAMES).toContain(name);
    }
  });
});
