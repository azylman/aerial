import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { StatusDot } from './StatusDot';

afterEach(cleanup);

describe('StatusDot', () => {
  it('renders neutral decorative defaults', () => {
    render(<StatusDot data-testid="dot" />);
    const el = screen.getByTestId('dot');
    expect(el.getAttribute('data-tone')).toBe('neutral');
    expect(el.getAttribute('data-pulse')).toBeNull();
    expect(el.getAttribute('data-ring')).toBeNull();
    expect(el.getAttribute('aria-hidden')).toBe('true');
    expect(el.className).toContain('bg-ink-muted');
    expect(el.className).toContain('size-2');
  });

  it('supports pulse, ring, custom color, aria-label, ref, and custom className', () => {
    const ref = createRef<HTMLSpanElement>();
    render(
      <StatusDot
        ref={ref}
        tone="ok"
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
    expect(el.style.getPropertyValue('--ae-status-dot-color')).toBe('rgb(255, 100, 150)');
    expect(el.className).toContain('bg-(--ae-status-dot-color)');
    expect(el.className).toContain('animate-pulse');
    expect(el.className).toContain('motion-reduce:animate-none');
    expect(el.className).toContain('[[data-motion=reduced]_&]:animate-none');
    expect(el.className).toContain('ring-2');
    expect(el.className).toContain('custom-dot');
    expect(el.className).not.toContain('bg-ok');
  });

  it('supports aria-labelledby and keeps whitespace-only aria-label decorative', () => {
    render(
      <>
        <span id="dot-label">Node healthy</span>
        <StatusDot tone="ok" aria-labelledby="dot-label" />
        <StatusDot data-testid="blank-dot" aria-label="   " />
      </>,
    );

    const labelled = screen.getByRole('img', { name: 'Node healthy' });
    expect(labelled.getAttribute('aria-hidden')).toBeNull();
    const blank = screen.getByTestId('blank-dot');
    expect(blank.getAttribute('role')).toBeNull();
    expect(blank.getAttribute('aria-hidden')).toBe('true');
  });
});
