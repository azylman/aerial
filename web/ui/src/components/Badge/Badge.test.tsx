import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Badge, type BadgeTone } from './Badge';

afterEach(cleanup);

describe('Badge', () => {
  it('renders defaults with neutral tone and proportional sans-serif', () => {
    render(<Badge>Idle</Badge>);
    const badge = screen.getByText('Idle');
    expect(badge.tagName).toBe('SPAN');
    expect(badge.getAttribute('data-tone')).toBe('neutral');
    expect(badge.classList.contains('font-mono')).toBe(false);
  });

  it('applies font-mono only when mono prop is true', () => {
    render(<Badge mono>v1.2.3</Badge>);
    const badge = screen.getByText('v1.2.3');
    expect(badge.classList.contains('font-mono')).toBe(true);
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
    expect(pulsingDot?.className).toContain('motion-reduce:animate-none');
    expect(pulsingDot?.className).toContain('[[data-motion=reduced]_&]:animate-none');

    rerender(<Badge>Plain</Badge>);
    const plainBadge = screen.getByText('Plain');
    expect(plainBadge.querySelector('[data-dot]')).toBeNull();
  });

  it.each<[BadgeTone, string[]]>([
    ['neutral', ['bg-surface-elevated']],
    ['accent', ['bg-accent-soft', 'text-accent']],
    ['ok', ['bg-ok-soft', 'text-ok']],
    ['info', ['bg-info-soft', 'text-info']],
    ['warn', ['bg-warn-soft', 'text-warn']],
    ['danger', ['border-danger-border', 'bg-danger-soft', 'text-danger']],
    ['media', ['bg-[var(--ae-media-scrim-strong)]']],
  ])('supports tone=%s', (tone, expectedClasses) => {
    render(<Badge tone={tone}>{tone}</Badge>);
    const badge = screen.getByText(tone);
    expect(badge.getAttribute('data-tone')).toBe(tone);
    for (const expectedClass of expectedClasses) {
      expect(badge.classList.contains(expectedClass)).toBe(true);
    }
  });
});
