import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Skeleton } from './Skeleton';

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
    expect(el.className).toContain('[[data-motion=reduced]_&]:animate-none');
  });

  it('renders multiple placeholders when count > 1 and clamps count < 1', () => {
    const { container, rerender } = render(<Skeleton data-testid="skeleton" count={3} />);
    expect(screen.getByTestId('skeleton').getAttribute('data-count')).toBe('3');
    expect(screen.getByTestId('skeleton').getAttribute('aria-hidden')).toBe('true');
    expect(container.querySelectorAll('[data-slot="skeleton-item"]')).toHaveLength(3);

    rerender(<Skeleton data-testid="skeleton" count={0} />);
    const clamped = screen.getByTestId('skeleton');
    expect(clamped.getAttribute('data-count')).toBeNull();
    expect(clamped.getAttribute('aria-hidden')).toBe('true');
    expect(clamped.className).toContain('animate-pulse');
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

  it('forwards className to the placeholder when a single skeleton has a label', () => {
    const { container } = render(
      <Skeleton variant="block" className="h-6" label="Loading preview" />,
    );
    const status = screen.getByRole('status');
    expect(status.getAttribute('aria-busy')).toBe('true');
    expect(status.getAttribute('data-count')).toBeNull();
    expect(status.className).not.toContain('h-6');
    const item = container.querySelector('[data-slot="skeleton-item"]');
    expect(item?.className).toContain('h-6');
    expect(screen.getByText('Loading preview').className).toContain('sr-only');
  });

  it('supports explicit role override without label', () => {
    render(<Skeleton role="status" aria-label="Loading title" />);
    const single = screen.getByRole('status', { name: 'Loading title' });
    expect(single.getAttribute('aria-busy')).toBe('true');
    expect(single.getAttribute('aria-hidden')).toBeNull();
  });

  it('infers status role from aria-label/aria-labelledby and ignores whitespace-only label', () => {
    render(
      <>
        <span id="skel-heading">Loading metrics</span>
        <Skeleton aria-labelledby="skel-heading" />
        <Skeleton aria-label="Loading summary" />
        <Skeleton data-testid="blank-skel" label="   " />
      </>,
    );

    const byLabelledBy = screen.getByRole('status', { name: 'Loading metrics' });
    expect(byLabelledBy.getAttribute('aria-hidden')).toBeNull();
    expect(byLabelledBy.getAttribute('aria-busy')).toBe('true');

    const byLabel = screen.getByRole('status', { name: 'Loading summary' });
    expect(byLabel.getAttribute('aria-hidden')).toBeNull();

    const blank = screen.getByTestId('blank-skel');
    expect(blank.getAttribute('role')).toBeNull();
    expect(blank.getAttribute('aria-hidden')).toBe('true');
  });
});
