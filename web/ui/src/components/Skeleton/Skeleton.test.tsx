import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Skeleton, type SkeletonVariant } from './Skeleton';

afterEach(cleanup);

describe('Skeleton', () => {
  it('renders a single decorative line placeholder by default', () => {
    render(<Skeleton data-testid="skeleton" />);
    const el = screen.getByTestId('skeleton');
    expect(el.getAttribute('data-variant')).toBe('line');
    expect(el.getAttribute('aria-hidden')).toBe('true');
    expect(el.getAttribute('role')).toBeNull();
    expect(el.getAttribute('aria-busy')).toBeNull();
    expect(el.className).toContain('animate-pulse');
    expect(el.className).toContain('motion-reduce:animate-none');
  });

  it.each<SkeletonVariant>(['line', 'block', 'circle'])('supports variant=%s', (variant) => {
    render(<Skeleton data-testid="skeleton" variant={variant} />);
    expect(screen.getByTestId('skeleton').getAttribute('data-variant')).toBe(variant);
  });

  it('renders multiple placeholders when count > 1 and clamps count < 1', () => {
    const { container, rerender } = render(<Skeleton data-testid="skeleton" count={3} />);
    expect(screen.getByTestId('skeleton').getAttribute('data-count')).toBe('3');
    expect(screen.getByTestId('skeleton').getAttribute('aria-hidden')).toBe('true');
    expect(container.querySelectorAll('[data-slot="skeleton-item"]')).toHaveLength(3);

    rerender(<Skeleton data-testid="skeleton" count={0} />);
    expect(container.querySelectorAll('[data-slot="skeleton-item"]')).toHaveLength(0);
    expect(screen.getByTestId('skeleton').getAttribute('aria-hidden')).toBe('true');
  });

  it('wraps with role="status", aria-busy="true", and sr-only label when label is provided', () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = render(
      <Skeleton
        ref={ref}
        variant="block"
        count={2}
        label="Loading build cards"
        className="custom-skeleton"
      />,
    );

    const status = screen.getByRole('status');
    expect(ref.current).toBe(status);
    expect(status.getAttribute('aria-busy')).toBe('true');
    expect(status.getAttribute('aria-hidden')).toBeNull();
    expect(status.className).toContain('custom-skeleton');
    expect(screen.getByText('Loading build cards').className).toContain('sr-only');
    expect(container.querySelectorAll('[data-slot="skeleton-item"]')).toHaveLength(2);
  });

  it('supports explicit role override on single and multi placeholders', () => {
    const { rerender } = render(<Skeleton role="status" aria-label="Loading title" />);
    const single = screen.getByRole('status', { name: 'Loading title' });
    expect(single.getAttribute('aria-busy')).toBe('true');
    expect(single.getAttribute('aria-hidden')).toBeNull();

    rerender(<Skeleton role="status" count={2} label="Loading list" />);
    const multi = screen.getByRole('status');
    expect(multi.getAttribute('aria-busy')).toBe('true');
    expect(screen.getByText('Loading list').className).toContain('sr-only');
  });
});
