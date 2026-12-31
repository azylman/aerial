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
    expect(el.className).toContain('bg-surface-elevated');
    expect(el.className).toContain('rounded-md');
    expect(el.className).toContain('size-9');
    expect(screen.getByTestId('glyph')).toBeTruthy();
  });

  it('forwards ref and merges custom className', () => {
    const ref = createRef<HTMLSpanElement>();
    render(<IconBadge ref={ref} tone="ok" size="sm" className="custom-icon-badge" />);
    expect(ref.current?.className).toContain('custom-icon-badge');
    expect(ref.current?.getAttribute('data-size')).toBe('sm');
    expect(ref.current?.className).toContain('size-8');
  });
});
