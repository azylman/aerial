import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Kbd, type KbdSize } from './Kbd';

afterEach(cleanup);

describe('Kbd', () => {
  it('renders a semantic <kbd> element with md default size', () => {
    render(<Kbd>Cmd</Kbd>);
    const el = screen.getByText('Cmd');
    expect(el.tagName).toBe('KBD');
    expect(el.getAttribute('data-size')).toBe('md');
    expect(el.className).toContain('font-mono');
  });

  it.each<[KbdSize, string]>([
    ['sm', 'text-[10px]'],
    ['md', 'text-[11px]'],
  ])('maps size=%s to %s', (size, expectedClass) => {
    render(<Kbd size={size}>K</Kbd>);
    expect(screen.getByText('K').className).toContain(expectedClass);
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
