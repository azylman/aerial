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
    ['monochrome', false],
  ])('renders variant=%s with expected fill structure', (variant, hasDefs) => {
    render(<BrandMark data-testid="mark" variant={variant} />);
    const svg = screen.getByTestId('mark');
    expect(svg.getAttribute('data-variant')).toBe(variant);
    expect(Boolean(svg.querySelector('defs'))).toBe(hasDefs);
    expect(svg.querySelectorAll('polygon')).toHaveLength(4);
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
        variant="monochrome"
        size="lg"
        className="custom-mark"
      />,
    );

    const el = screen.getByRole('img', { name: 'Aerial' });
    expect(ref.current).toBe(el);
    expect(el.getAttribute('aria-hidden')).toBeNull();
    expect(el.getAttribute('class')).toContain('custom-mark');
  });

  it('supports aria-labelledby and keeps whitespace-only aria-label decorative', () => {
    render(
      <>
        <span id="brand-title">Aerial emblem</span>
        <BrandMark aria-labelledby="brand-title" />
        <BrandMark data-testid="blank-label" aria-label="   " />
      </>,
    );

    const labelled = screen.getByRole('img', { name: 'Aerial emblem' });
    expect(labelled.getAttribute('aria-hidden')).toBeNull();

    const blank = screen.getByTestId('blank-label');
    expect(blank.getAttribute('role')).toBeNull();
    expect(blank.getAttribute('aria-hidden')).toBe('true');
  });
});
