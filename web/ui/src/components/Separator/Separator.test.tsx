import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Separator } from './Separator';

afterEach(cleanup);

describe('Separator', () => {
  it('renders horizontal separator by default with bg-border styling', () => {
    render(<Separator className="custom-sep" />);
    const sep = screen.getByRole('separator');
    expect(sep.getAttribute('aria-orientation')).toBe('horizontal');
    expect(sep.getAttribute('data-orientation')).toBe('horizontal');
    expect(sep.className).toContain('bg-border');
    expect(sep.className).toContain('custom-sep');
  });

  it('supports vertical orientation and callback className', () => {
    render(
      <Separator
        orientation="vertical"
        className={(s) => (s.orientation === 'vertical' ? 'is-vert' : 'is-horiz')}
      />,
    );
    const sep = screen.getByRole('separator');
    expect(sep.getAttribute('aria-orientation')).toBe('vertical');
    expect(sep.getAttribute('data-orientation')).toBe('vertical');
    expect(sep.className).toContain('bg-border');
    expect(sep.className).toContain('is-vert');
  });
});
