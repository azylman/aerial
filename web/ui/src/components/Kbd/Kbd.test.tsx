import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Kbd } from './Kbd';

afterEach(cleanup);

describe('Kbd', () => {
  it('renders a semantic <kbd> element with md default size', () => {
    render(<Kbd>Cmd</Kbd>);
    const el = screen.getByText('Cmd');
    expect(el.tagName).toBe('KBD');
    expect(el.getAttribute('data-size')).toBe('md');
    expect(el.className).toContain('font-mono');
  });

  it('forwards ref and merges custom className', () => {
    const ref = createRef<HTMLElement>();
    render(
      <Kbd ref={ref} size="sm" className="custom-kbd">
        Esc
      </Kbd>,
    );
    expect(ref.current?.tagName).toBe('KBD');
    expect(ref.current?.className).toContain('custom-kbd');
  });
});
