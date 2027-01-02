import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Icon, ICON_NAMES, MaskIcon } from './Icon';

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
    expect(svg?.getAttribute('stroke-width')).toBe('1.75');
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(svg?.getAttribute('role')).toBeNull();
    expect(svg?.getAttribute('aria-label')).toBeNull();
    expect(svg?.getAttribute('focusable')).toBe('false');
    expect(svg?.classList.contains('shrink-0')).toBe(true);
    expect(svg?.classList.contains('custom-icon')).toBe(true);
    expect(svg?.querySelector('path')?.getAttribute('d')).toBeTruthy();
  });

  it('renders an accessible img landmark when label is provided', () => {
    render(<Icon name="warning" size={20} label="Warning status" />);

    const svg = screen.getByRole('img', { name: 'Warning status' });
    expect(svg.getAttribute('width')).toBe('20');
    expect(svg.getAttribute('height')).toBe('20');
    expect(svg.getAttribute('aria-hidden')).toBeNull();
  });

  it('treats empty label as decorative', () => {
    render(<Icon name="check" label="" data-testid="empty-label" />);

    const svg = screen.getByTestId('empty-label');
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('role')).toBeNull();
    expect(svg.getAttribute('aria-label')).toBeNull();
  });

  it('detects aria-label and aria-labelledby and removes aria-hidden', () => {
    render(
      <>
        <Icon name="info" aria-label="More information" />
        <span id="icon-heading">System warning</span>
        <Icon name="warning" aria-labelledby="icon-heading" />
      </>,
    );

    const byLabel = screen.getByRole('img', { name: 'More information' });
    expect(byLabel.getAttribute('aria-hidden')).toBeNull();
    expect(byLabel.getAttribute('aria-label')).toBe('More information');

    const byLabelledBy = screen.getByRole('img', { name: 'System warning' });
    expect(byLabelledBy.getAttribute('aria-hidden')).toBeNull();
    expect(byLabelledBy.getAttribute('aria-labelledby')).toBe('icon-heading');
  });

  it('fills solid glyphs instead of stroking', () => {
    render(<Icon name="dot" size={10} data-testid="dot-icon" />);

    const svg = screen.getByTestId('dot-icon');
    expect(svg.getAttribute('fill')).toBe('currentColor');
    expect(svg.getAttribute('stroke')).toBe('none');
  });

  it('exposes a frozen icon name registry', () => {
    expect(Object.isFrozen(ICON_NAMES)).toBe(true);
  });

  it('includes shared UI chrome and media icons', () => {
    const required = [
      'arrow-left',
      'arrow-right',
      'arrow-up-right',
      'arrow-down',
      'chevron-left',
      'chevron-right',
      'chevron-down',
      'chevron-up',
      'check',
      'x',
      'alert-triangle',
      'play',
      'pause',
      'skip-back',
      'skip-forward',
      'volume-1',
      'volume-2',
      'volume-x',
      'star',
      'umbrella',
      'plus',
      'minus',
    ] as const;

    for (const name of required) {
      expect(ICON_NAMES).toContain(name);
      const { unmount } = render(<Icon name={name} data-testid={`icon-${name}`} />);
      const svg = screen.getByTestId(`icon-${name}`);
      expect(svg.getAttribute('data-name')).toBe(name);
      expect(svg.querySelector('path')?.getAttribute('d')).toBeTruthy();
      unmount();
    }
  });
});

describe('MaskIcon', () => {
  it('renders a decorative currentColor masked span by default and supports accessible labels', () => {
    const { rerender } = render(<MaskIcon src="/icons/github.svg" size={18} className="custom-mask" />);
    const el = document.querySelector('[data-slot="mask-icon"]');
    expect(el).not.toBeNull();
    expect(el?.getAttribute('aria-hidden')).toBe('true');
    expect(el?.getAttribute('role')).toBeNull();
    expect(el?.classList.contains('bg-current')).toBe(true);
    expect(el?.classList.contains('forced-colors:forced-color-adjust-none')).toBe(true);
    expect(el?.classList.contains('forced-colors:bg-[CanvasText]')).toBe(true);
    expect(el?.classList.contains('custom-mask')).toBe(true);
    expect(el?.getAttribute('style')).toContain('18px');
    expect(el?.getAttribute('style')).toContain('/icons/github.svg');

    rerender(<MaskIcon src="/icons/github.svg" label="GitHub logo" />);
    const labeled = screen.getByRole('img', { name: 'GitHub logo' });
    expect(labeled.getAttribute('aria-hidden')).toBeNull();
  });
});
