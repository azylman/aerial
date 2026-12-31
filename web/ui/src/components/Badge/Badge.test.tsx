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

  it('supports xs size and pill/square shapes', () => {
    render(
      <>
        <Badge size="xs" tone="accent">
          12
        </Badge>
        <Badge size="xs" shape="square" tone="info">
          NEW
        </Badge>
      </>,
    );

    const counter = screen.getByText('12');
    expect(counter.getAttribute('data-size')).toBe('xs');
    expect(counter.getAttribute('data-shape')).toBe('pill');
    expect(counter.className).toContain('rounded-full');
    expect(counter.className).toContain('px-1.5');
    expect(counter.className).toContain('text-[10px]');

    const square = screen.getByText('NEW');
    expect(square.getAttribute('data-size')).toBe('xs');
    expect(square.getAttribute('data-shape')).toBe('square');
    expect(square.className).toContain('rounded-md');
    expect(square.className).not.toContain('rounded-full');
  });

  it('supports default, media, and media-strong surfaces using media overlay tokens', () => {
    render(
      <>
        <Badge tone="ok">Standard</Badge>
        <Badge surface="media" tone="danger" dot="pulse">
          LIVE
        </Badge>
        <Badge surface="media-strong" size="sm">
          4K
        </Badge>
      </>,
    );

    const standard = screen.getByText('Standard');
    expect(standard.getAttribute('data-surface')).toBe('default');
    expect(standard.className).toContain('bg-surface');
    expect(standard.className).toContain('text-ok');

    const media = screen.getByText('LIVE');
    expect(media.getAttribute('data-surface')).toBe('media');
    expect(media.className).toContain('--ae-media-scrim-rgb');
    expect(media.className).toContain('--ae-media-ink-rgb');
    expect(media.className).not.toContain('bg-surface');
    expect(media.className).not.toContain('dark:bg-danger-soft');
    expect(media.querySelector('[data-dot="pulse"]')).toBeTruthy();

    const strong = screen.getByText('4K');
    expect(strong.getAttribute('data-surface')).toBe('media-strong');
    expect(strong.className).toContain('--ae-media-scrim-rgb');
    expect(strong.className).toContain('--ae-media-ink-rgb');
    expect(strong.className).toContain('--ae-media-ink');
  });
});
