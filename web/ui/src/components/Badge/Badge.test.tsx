import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Badge, type BadgeSize, type BadgeTone } from './Badge';

afterEach(cleanup);

describe('Badge', () => {
  it('renders defaults with neutral tone and md size', () => {
    render(<Badge>Idle</Badge>);
    const badge = screen.getByText('Idle');
    expect(badge.tagName).toBe('SPAN');
    expect(badge.getAttribute('data-tone')).toBe('neutral');
    expect(badge.getAttribute('data-size')).toBe('md');
  });

  it.each<BadgeTone>(['neutral', 'accent', 'ok', 'info', 'warn', 'danger'])(
    'supports tone=%s',
    (tone) => {
      render(<Badge tone={tone}>{tone}</Badge>);
      const badge = screen.getByText(tone);
      expect(badge.getAttribute('data-tone')).toBe(tone);
    },
  );

  it.each<BadgeSize>(['sm', 'md'])('supports size=%s', (size) => {
    render(<Badge size={size}>{size}</Badge>);
    const badge = screen.getByText(size);
    expect(badge.getAttribute('data-size')).toBe(size);
  });

  it('forwards ref, className, and arbitrary span attributes', () => {
    const ref = createRef<HTMLSpanElement>();
    render(
      <Badge ref={ref} tone="ok" size="sm" className="custom-badge" id="status-badge">
        Healthy
      </Badge>,
    );
    const badge = screen.getByText('Healthy');
    expect(ref.current).toBe(badge);
    expect(badge.className).toContain('custom-badge');
    expect(badge.id).toBe('status-badge');
  });
});
