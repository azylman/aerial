import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Badge } from './Badge';

afterEach(cleanup);

describe('Badge', () => {
  it('renders defaults with neutral tone, md size, monospace font, and tabular numerals', () => {
    render(<Badge>Idle</Badge>);
    const badge = screen.getByText('Idle');
    expect(badge.tagName).toBe('SPAN');
    expect(badge.getAttribute('data-tone')).toBe('neutral');
    expect(badge.getAttribute('data-size')).toBe('md');
    expect(badge.className).toContain('font-mono');
    expect(badge.className).toContain('tabular-nums');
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
