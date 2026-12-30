import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Badge } from './Badge';

afterEach(cleanup);

describe('Badge', () => {
  it('renders defaults with neutral tone and md size', () => {
    render(<Badge>Idle</Badge>);
    const badge = screen.getByText('Idle');
    expect(badge.tagName).toBe('SPAN');
    expect(badge.getAttribute('data-tone')).toBe('neutral');
    expect(badge.getAttribute('data-size')).toBe('md');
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

  it('renders static and pulsing leading dots inheriting currentColor', () => {
    const { rerender } = render(<Badge dot>Online</Badge>);
    const staticBadge = screen.getByText('Online');
    const staticDot = staticBadge.querySelector('[data-dot="static"]');
    expect(staticDot).toBeTruthy();
    expect(staticDot?.getAttribute('aria-hidden')).toBe('true');
    expect(staticDot?.className).toContain('bg-current');
    expect(staticDot?.className).not.toContain('animate-pulse');

    rerender(<Badge dot="pulse">Syncing</Badge>);
    const pulsingBadge = screen.getByText('Syncing');
    const pulsingDot = pulsingBadge.querySelector('[data-dot="pulse"]');
    expect(pulsingDot).toBeTruthy();
    expect(pulsingDot?.className).toContain('animate-pulse');

    rerender(<Badge>Plain</Badge>);
    const plainBadge = screen.getByText('Plain');
    expect(plainBadge.querySelector('[data-dot]')).toBeNull();
  });
});
