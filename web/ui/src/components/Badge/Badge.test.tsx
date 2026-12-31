import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Badge, type BadgeTone } from './Badge';

afterEach(cleanup);

describe('Badge', () => {
  it('renders defaults with neutral tone and compact pill sizing', () => {
    render(<Badge>Idle</Badge>);
    const badge = screen.getByText('Idle');
    expect(badge.tagName).toBe('SPAN');
    expect(badge.getAttribute('data-tone')).toBe('neutral');
    expect(badge.getAttribute('data-size')).toBeNull();
    expect(badge.getAttribute('data-surface')).toBeNull();
    expect(badge.className).toContain('rounded-full');
    expect(badge.className).toContain('px-2');
    expect(badge.className).toContain('py-0.5');
    expect(badge.className).toContain('text-[11px]');
    expect(badge.className).toContain('leading-4');
  });

  it('forwards ref, className, and arbitrary span attributes', () => {
    const ref = createRef<HTMLSpanElement>();
    render(
      <Badge ref={ref} tone="ok" className="custom-badge" id="status-badge">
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

  it.each<[BadgeTone, string]>([
    ['neutral', 'bg-surface-elevated'],
    ['accent', 'text-accent'],
    ['ok', 'text-ok'],
    ['info', 'text-info'],
    ['warn', 'text-warn'],
    ['danger', 'text-danger'],
    ['media', 'bg-[rgb(var(--ae-media-scrim-rgb)/0.80)]'],
  ])('supports tone=%s', (tone, expectedClass) => {
    render(<Badge tone={tone}>{tone}</Badge>);
    const badge = screen.getByText(tone);
    expect(badge.getAttribute('data-tone')).toBe(tone);
    expect(badge.getAttribute('data-size')).toBeNull();
    expect(badge.getAttribute('data-surface')).toBeNull();
    expect(badge.className).toContain(expectedClass);
  });

  it('renders media tone with scrim tokens and pulsing dot without standard surface classes', () => {
    render(
      <Badge tone="media" dot="pulse">
        LIVE
      </Badge>,
    );

    const media = screen.getByText('LIVE');
    expect(media.getAttribute('data-tone')).toBe('media');
    expect(media.getAttribute('data-surface')).toBeNull();
    expect(media.className).toContain('bg-[rgb(var(--ae-media-scrim-rgb)/0.80)]');
    expect(media.className).toContain('backdrop-blur-sm');
    expect(media.className).not.toContain('bg-surface');
    expect(media.querySelector('[data-dot="pulse"]')).toBeTruthy();
  });
});
