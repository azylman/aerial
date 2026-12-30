import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { BrandMark, type BrandMarkVariant } from './BrandMark';

afterEach(cleanup);

describe('BrandMark', () => {
  it('renders gradient md defaults as decorative SVG with unique gradient IDs', () => {
    const { container } = render(
      <>
        <BrandMark data-testid="first" />
        <BrandMark data-testid="second" />
      </>,
    );

    const first = screen.getByTestId('first');
    const second = screen.getByTestId('second');
    expect(first.getAttribute('data-variant')).toBe('gradient');
    expect(first.getAttribute('data-size')).toBe('md');
    expect(first.getAttribute('aria-hidden')).toBe('true');
    expect(first.getAttribute('role')).toBeNull();
    expect(first.getAttribute('class')).toContain('size-8');

    const ids = [...container.querySelectorAll('linearGradient')].map((el) => el.id);
    expect(ids).toHaveLength(4);
    expect(new Set(ids).size).toBe(4);
    expect(second.getAttribute('data-variant')).toBe('gradient');
  });

  it.each<[BrandMarkVariant, boolean]>([
    ['gradient', true],
    ['flat', false],
    ['monochrome', false],
  ])('renders variant=%s with expected fill structure', (variant, hasDefs) => {
    render(<BrandMark data-testid="mark" variant={variant} />);
    const svg = screen.getByTestId('mark');
    expect(svg.getAttribute('data-variant')).toBe(variant);
    expect(Boolean(svg.querySelector('defs'))).toBe(hasDefs);
    expect(svg.querySelectorAll('polygon')).toHaveLength(4);
    if (variant === 'gradient') {
      const stopColors = [...svg.querySelectorAll('stop')].map((el) =>
        el.getAttribute('stop-color'),
      );
      expect(stopColors).toEqual([
        'var(--ae-canvas)',
        'var(--ae-surface-elevated)',
        'var(--ae-accent)',
        'var(--ae-info)',
      ]);
      expect(svg.querySelector('rect')?.getAttribute('stroke')).toBe('var(--ae-border)');
    }
    if (variant === 'flat') {
      expect(svg.querySelector('rect')?.getAttribute('fill')).toBe('var(--ae-surface-elevated)');
    }
    if (variant === 'monochrome') {
      expect(svg.querySelector('rect')).toBeNull();
      expect(svg.querySelector('g')?.getAttribute('fill')).toBe('currentColor');
    }
  });

  it('supports accessible labeling, ref forwarding, and custom className', () => {
    const ref = createRef<SVGSVGElement>();
    render(
      <BrandMark
        ref={ref}
        aria-label="Aerial"
        variant="flat"
        size="lg"
        className="custom-mark"
      />,
    );

    const el = screen.getByRole('img', { name: 'Aerial' });
    expect(ref.current).toBe(el);
    expect(el.getAttribute('aria-hidden')).toBeNull();
    expect(el.getAttribute('class')).toContain('custom-mark');
  });
});
