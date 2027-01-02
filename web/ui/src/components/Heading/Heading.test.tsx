import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  Heading,
  type HeadingLevel,
  type HeadingSize,
  type HeadingTone,
} from './Heading';

afterEach(cleanup);

describe('Heading', () => {
  it('renders defaults as h2 with xl size, ref forwarding, and layout className', () => {
    const ref = createRef<HTMLHeadingElement>();
    render(
      <Heading ref={ref} className="mb-2">
        Overview
      </Heading>,
    );
    const el = screen.getByRole('heading', { level: 2, name: 'Overview' });
    expect(ref.current).toBe(el);
    expect(el.tagName).toBe('H2');
    expect(el.getAttribute('data-slot')).toBe('heading');
    expect(el.getAttribute('data-level')).toBe('2');
    expect(el.getAttribute('data-size')).toBe('xl');
    expect(el.getAttribute('data-tone')).toBe('default');
    expect(el.className).toContain('font-bold');
    expect(el.className).toContain('tracking-tight');
    expect(el.className).toContain('leading-tight');
    expect(el.className).toContain('text-balance');
    expect(el.className).toContain('text-xl');
    expect(el.className).toContain('text-ink');
    expect(el.className).toContain('mb-2');
  });

  it('maps levels 1-6 to matching tags and default sizes', () => {
    const expected: Array<[HeadingLevel, HeadingSize, string]> = [
      [1, '2xl', 'text-2xl'],
      [2, 'xl', 'text-xl'],
      [3, 'lg', 'text-lg'],
      [4, 'md', 'text-base'],
      [5, 'sm', 'text-sm'],
      [6, 'xs', 'text-xs'],
    ];

    render(
      <>
        {expected.map(([level]) => (
          <Heading key={level} level={level}>
            level-{level}
          </Heading>
        ))}
      </>,
    );

    for (const [level, size, cls] of expected) {
      const el = screen.getByRole('heading', { level, name: `level-${level}` });
      expect(el.tagName).toBe(`H${level}`);
      expect(el.getAttribute('data-level')).toBe(String(level));
      expect(el.getAttribute('data-size')).toBe(size);
      expect(el.className).toContain(cls);
    }
  });

  it('supports overriding tag with as and size independently from level', () => {
    render(
      <>
        <Heading level={1} as="div" size="3xl">
          Hero div
        </Heading>
        <Heading level={3} as="span" size="sm">
          Inline span
        </Heading>
      </>,
    );

    const hero = screen.getByText('Hero div');
    expect(hero.tagName).toBe('DIV');
    expect(hero.getAttribute('data-level')).toBe('1');
    expect(hero.getAttribute('data-size')).toBe('3xl');
    expect(hero.className).toContain('text-3xl');

    const inline = screen.getByText('Inline span');
    expect(inline.tagName).toBe('SPAN');
    expect(inline.getAttribute('data-level')).toBe('3');
    expect(inline.getAttribute('data-size')).toBe('sm');
    expect(inline.className).toContain('text-sm');
  });

  it('supports tone, align, truncate, and mono options', () => {
    const tones: Array<[HeadingTone, string]> = [
      ['default', 'text-ink'],
      ['muted', 'text-ink-muted'],
      ['accent', 'text-accent'],
      ['media', 'text-media-ink'],
    ];

    render(
      <>
        {tones.map(([tone]) => (
          <Heading key={tone} tone={tone}>
            tone-{tone}
          </Heading>
        ))}
        <Heading align="center" truncate mono>
          Mono Title
        </Heading>
      </>,
    );

    for (const [tone, cls] of tones) {
      const el = screen.getByText(`tone-${tone}`);
      expect(el.getAttribute('data-tone')).toBe(tone);
      expect(el.className).toContain(cls);
    }

    const mono = screen.getByText('Mono Title');
    expect(mono.className).toContain('text-center');
    expect(mono.className).toContain('min-w-0');
    expect(mono.className).toContain('truncate');
    expect(mono.className).toContain('font-mono');
    expect(mono.className).not.toContain('text-balance');

    const balanced = screen.getByText('tone-default');
    expect(balanced.className).toContain('text-balance');
  });
});
