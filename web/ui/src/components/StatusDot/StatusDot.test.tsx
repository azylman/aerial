import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { StatusDot, type StatusDotSize, type StatusDotTone } from './StatusDot';

afterEach(cleanup);

describe('StatusDot', () => {
  it('renders neutral sm decorative defaults', () => {
    render(<StatusDot data-testid="dot" />);
    const el = screen.getByTestId('dot');
    expect(el.getAttribute('data-tone')).toBe('neutral');
    expect(el.getAttribute('data-size')).toBe('sm');
    expect(el.getAttribute('data-pulse')).toBeNull();
    expect(el.getAttribute('data-ring')).toBeNull();
    expect(el.getAttribute('aria-hidden')).toBe('true');
    expect(el.className).toContain('bg-ink-muted');
    expect(el.className).toContain('size-2');
  });

  it.each<[StatusDotTone, string]>([
    ['neutral', 'bg-ink-muted'],
    ['accent', 'bg-accent'],
    ['ok', 'bg-ok'],
    ['info', 'bg-info'],
    ['warn', 'bg-warn'],
    ['danger', 'bg-danger'],
  ])('maps tone=%s to %s', (tone, expectedClass) => {
    render(<StatusDot data-testid="dot" tone={tone} />);
    expect(screen.getByTestId('dot').className).toContain(expectedClass);
  });

  it.each<[StatusDotSize, string]>([
    ['xs', 'size-1.5'],
    ['sm', 'size-2'],
    ['md', 'size-2.5'],
  ])('maps size=%s to %s', (size, expectedClass) => {
    render(<StatusDot data-testid="dot" size={size} />);
    expect(screen.getByTestId('dot').className).toContain(expectedClass);
  });

  it('supports pulse, ring, custom color, aria-label, ref, and custom className', () => {
    const ref = createRef<HTMLSpanElement>();
    render(
      <StatusDot
        ref={ref}
        tone="ok"
        size="md"
        pulse
        ring
        color="rgb(255, 100, 150)"
        aria-label="Camera online"
        className="custom-dot"
      />,
    );

    const el = screen.getByRole('img', { name: 'Camera online' });
    expect(ref.current).toBe(el);
    expect(el.getAttribute('aria-hidden')).toBeNull();
    expect(el.getAttribute('data-pulse')).toBe('true');
    expect(el.getAttribute('data-ring')).toBe('true');
    expect(el.style.backgroundColor).toBe('rgb(255, 100, 150)');
    expect(el.className).toContain('animate-pulse');
    expect(el.className).toContain('motion-reduce:animate-none');
    expect(el.className).toContain('ring-2');
    expect(el.className).toContain('custom-dot');
    expect(el.className).not.toContain('bg-ok');
  });
});
