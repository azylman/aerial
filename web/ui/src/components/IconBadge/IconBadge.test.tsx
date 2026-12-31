import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { IconBadge } from './IconBadge';

afterEach(cleanup);

describe('IconBadge', () => {
  it('renders neutral md rounded defaults', () => {
    render(
      <IconBadge data-testid="badge">
        <svg data-testid="glyph" />
      </IconBadge>,
    );
    const el = screen.getByTestId('badge');
    expect(el.getAttribute('data-tone')).toBe('neutral');
    expect(el.getAttribute('data-size')).toBe('md');
    expect(el.getAttribute('data-shape')).toBe('rounded');
    expect(el.className).toContain('bg-surface-elevated');
    expect(el.className).toContain('rounded-lg');
    expect(el.className).toContain('size-9');
    expect(screen.getByTestId('glyph')).toBeTruthy();
  });

  it('forwards ref and merges custom className', () => {
    const ref = createRef<HTMLSpanElement>();
    render(<IconBadge ref={ref} tone="ok" shape="circle" className="custom-icon-badge" />);
    expect(ref.current?.className).toContain('custom-icon-badge');
    expect(ref.current?.getAttribute('data-shape')).toBe('circle');
  });

  it('supports xl size with size-16 and rounded-xl for rounded shape while preserving circle', () => {
    render(
      <>
        <IconBadge data-testid="xl-rounded" size="xl" tone="accent" />
        <IconBadge data-testid="xl-circle" size="xl" shape="circle" tone="info" />
      </>,
    );

    const rounded = screen.getByTestId('xl-rounded');
    expect(rounded.getAttribute('data-size')).toBe('xl');
    expect(rounded.className).toContain('size-16');
    expect(rounded.className).toContain('[&_svg]:size-8');
    expect(rounded.className).toContain('rounded-xl');
    expect(rounded.className).not.toContain('rounded-lg');

    const circle = screen.getByTestId('xl-circle');
    expect(circle.getAttribute('data-size')).toBe('xl');
    expect(circle.className).toContain('size-16');
    expect(circle.className).toContain('rounded-full');
  });
});
