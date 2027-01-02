import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Text, type TextAs, type TextSize, type TextTone, type TextWeight } from './Text';

afterEach(cleanup);

describe('Text', () => {
  it('renders defaults as a p element with ref forwarding and layout className', () => {
    const ref = createRef<HTMLParagraphElement>();
    render(
      <Text ref={ref} className="mt-2 min-w-0">
        Body copy
      </Text>,
    );
    const el = screen.getByText('Body copy');
    expect(ref.current).toBe(el);
    expect(el.tagName).toBe('P');
    expect(el.getAttribute('data-slot')).toBe('text');
    expect(el.getAttribute('data-size')).toBe('sm');
    expect(el.getAttribute('data-tone')).toBe('default');
    expect(el.getAttribute('data-weight')).toBe('normal');
    expect(el.className).toContain('text-sm');
    expect(el.className).toContain('text-ink');
    expect(el.className).toContain('font-normal');
    expect(el.className).toContain('mt-2');
    expect(el.className).toContain('min-w-0');
  });

  it('supports polymorphic as elements and element-specific attributes', () => {
    const tags: TextAs[] = ['p', 'span', 'div', 'label', 'strong', 'em', 'small', 'code'];
    render(
      <>
        {tags.map((tag) => (
          <Text key={tag} as={tag} {...(tag === 'label' ? { htmlFor: 'field-id' } : {})}>
            tag-{tag}
          </Text>
        ))}
      </>,
    );

    for (const tag of tags) {
      const el = screen.getByText(`tag-${tag}`);
      expect(el.tagName).toBe(tag.toUpperCase());
      if (tag === 'label') {
        expect(el.getAttribute('for')).toBe('field-id');
      }
    }
  });

  it('maps size, tone, weight, and align props to semantic classes and data attributes', () => {
    const sizes: Array<[TextSize, string]> = [
      ['xs', 'text-xs'],
      ['sm', 'text-sm'],
      ['base', 'text-base'],
      ['lg', 'text-lg'],
    ];
    const tones: Array<[TextTone, string]> = [
      ['default', 'text-ink'],
      ['muted', 'text-ink-muted'],
      ['subtle', 'text-ink-subtle'],
      ['accent', 'text-accent'],
      ['ok', 'text-ok'],
      ['info', 'text-info'],
      ['warn', 'text-warn'],
      ['danger', 'text-danger'],
      ['media', 'text-media-ink'],
    ];
    const weights: Array<[TextWeight, string]> = [
      ['normal', 'font-normal'],
      ['medium', 'font-medium'],
      ['semibold', 'font-semibold'],
      ['bold', 'font-bold'],
    ];

    render(
      <>
        {sizes.map(([size]) => (
          <Text key={`size-${size}`} size={size}>
            size-{size}
          </Text>
        ))}
        {tones.map(([tone]) => (
          <Text key={`tone-${tone}`} tone={tone}>
            tone-{tone}
          </Text>
        ))}
        {weights.map(([weight]) => (
          <Text key={`weight-${weight}`} weight={weight}>
            weight-{weight}
          </Text>
        ))}
        <Text align="left">align-left</Text>
        <Text align="center">align-center</Text>
        <Text align="right">align-right</Text>
      </>,
    );

    for (const [size, cls] of sizes) {
      const el = screen.getByText(`size-${size}`);
      expect(el.getAttribute('data-size')).toBe(size);
      expect(el.className).toContain(cls);
    }
    for (const [tone, cls] of tones) {
      const el = screen.getByText(`tone-${tone}`);
      expect(el.getAttribute('data-tone')).toBe(tone);
      expect(el.className).toContain(cls);
    }
    for (const [weight, cls] of weights) {
      const el = screen.getByText(`weight-${weight}`);
      expect(el.getAttribute('data-weight')).toBe(weight);
      expect(el.className).toContain(cls);
    }
    expect(screen.getByText('align-left').className).toContain('text-left');
    expect(screen.getByText('align-center').className).toContain('text-center');
    expect(screen.getByText('align-right').className).toContain('text-right');
  });

  it('applies mono, tabular, truncate, and uppercase flags only when enabled', () => {
    render(
      <>
        <Text as="span">plain</Text>
        <Text as="span" mono tabular truncate uppercase>
          metrics-label
        </Text>
      </>,
    );

    const plain = screen.getByText('plain');
    expect(plain.className).not.toContain('font-mono');
    expect(plain.className).not.toContain('tabular-nums');
    expect(plain.className).not.toContain('truncate');
    expect(plain.className).not.toContain('uppercase');
    expect(plain.className).not.toContain('tracking-wider');

    const label = screen.getByText('metrics-label');
    expect(label.className).toContain('font-mono');
    expect(label.className).toContain('tabular-nums');
    expect(label.className).toContain('min-w-0');
    expect(label.className).toContain('truncate');
    expect(label.className).toContain('uppercase');
    expect(label.className).toContain('tracking-wider');
  });
});
