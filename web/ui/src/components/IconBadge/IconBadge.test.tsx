import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  IconBadge,
  type IconBadgeShape,
  type IconBadgeSize,
  type IconBadgeTone,
} from './IconBadge';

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

  it.each<[IconBadgeTone, string]>([
    ['neutral', 'bg-surface-elevated'],
    ['accent', 'bg-accent-soft'],
    ['ok', 'bg-ok-soft'],
    ['info', 'bg-info-soft'],
    ['warn', 'bg-warn-soft'],
    ['danger', 'bg-danger-soft'],
  ])('maps tone=%s to %s', (tone, expectedClass) => {
    render(<IconBadge data-testid="badge" tone={tone} />);
    expect(screen.getByTestId('badge').className).toContain(expectedClass);
  });

  it.each<[IconBadgeSize, string]>([
    ['xs', 'size-6'],
    ['sm', 'size-8'],
    ['md', 'size-9'],
    ['lg', 'size-11'],
  ])('maps size=%s to %s', (size, expectedClass) => {
    render(<IconBadge data-testid="badge" size={size} />);
    expect(screen.getByTestId('badge').className).toContain(expectedClass);
  });

  it.each<[IconBadgeShape, string]>([
    ['rounded', 'rounded-lg'],
    ['circle', 'rounded-full'],
  ])('maps shape=%s to %s', (shape, expectedClass) => {
    render(<IconBadge data-testid="badge" shape={shape} />);
    expect(screen.getByTestId('badge').className).toContain(expectedClass);
  });

  it('forwards ref and merges custom className', () => {
    const ref = createRef<HTMLSpanElement>();
    render(<IconBadge ref={ref} tone="ok" shape="circle" className="custom-icon-badge" />);
    expect(ref.current?.className).toContain('custom-icon-badge');
    expect(ref.current?.getAttribute('data-shape')).toBe('circle');
  });
});
