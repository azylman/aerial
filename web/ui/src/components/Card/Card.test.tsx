import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  type CardPadding,
  type CardSize,
  type CardTone,
} from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with default variant, md size, and default tone', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('default');
    expect(card.getAttribute('data-elevation')).toBe('sm');
    expect(card.getAttribute('data-size')).toBe('md');
    expect(card.getAttribute('data-tone')).toBe('default');
    expect(card.getAttribute('data-interactive')).toBeNull();
    expect(card.getAttribute('data-selected')).toBeNull();
    expect(card.textContent).toBe('Plain content');
  });

  it.each<[CardTone, string]>([
    ['accent', 'border-accent-border'],
    ['ok', 'border-ok-border'],
    ['info', 'border-info-border'],
    ['warn', 'border-warn-border'],
    ['danger', 'border-danger-border'],
  ])('applies border class and data-tone for tone=%s', (tone, borderClass) => {
    render(<Card data-testid="card" tone={tone} />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-tone')).toBe(tone);
    expect(card.className).toContain(borderClass);
  });

  it('applies interactive transition and hover border classes when interactive is true', () => {
    render(<Card data-testid="card" interactive />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-interactive')).toBe('true');
    expect(card.className).toContain('transition-[border-color,box-shadow]');
    expect(card.className).toContain('hover:border-accent-border');
  });

  it.each<[CardTone, string]>([
    ['default', 'hover:border-accent-border'],
    ['accent', 'hover:border-accent-border'],
    ['ok', 'hover:border-ok-border'],
    ['info', 'hover:border-info-border'],
    ['warn', 'hover:border-warn-border'],
    ['danger', 'hover:border-danger-border'],
  ])('preserves tone hover border when interactive and tone=%s', (tone, hoverClass) => {
    render(<Card data-testid="card" interactive tone={tone} />);
    const card = screen.getByTestId('card');
    expect(card.className).toContain(hoverClass);
    if (tone !== 'default' && tone !== 'accent') {
      expect(card.className).not.toContain('hover:border-accent-border');
    }
  });

  it('applies selected border and ring classes without dropping glass shadow classes on default', () => {
    render(<Card data-testid="card" variant="default" selected />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-selected')).toBe('true');
    expect(card.className).toContain('border-accent');
    expect(card.className).toContain('ring-1');
    expect(card.className).toContain('ring-accent');
    expect(card.className).toContain('shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)]');
  });

  it.each([
    ['default', 'bg-[var(--ae-glass-card)]'],
    ['recessed', 'bg-canvas'],
    ['inset', 'bg-[var(--ae-glass-inset)]'],
  ] as const)('applies canonical surface class for variant=%s', (variant, bgClass) => {
    render(<Card data-testid="card" variant={variant} />);
    expect(screen.getByTestId('card').className).toContain(bgClass);
  });

  it('applies inset glass styling with shadow-none for variant="inset"', () => {
    render(<Card data-testid="card" variant="inset" elevation="md" />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('inset');
    expect(card.getAttribute('data-elevation')).toBe('md');
    expect(card.className).toContain('rounded-lg');
    expect(card.className).toContain('border-[var(--ae-glass-hairline)]');
    expect(card.className).toContain('bg-[var(--ae-glass-inset)]');
    expect(card.className).toContain('shadow-none');
    expect(card.className).not.toContain('var(--ae-glass-shadow)');
  });

  it('applies md glass shadow when elevation="md" on default variant', () => {
    render(<Card data-testid="card" variant="default" elevation="md" />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-elevation')).toBe('md');
    expect(card.className).toContain('shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)]');
  });

  it.each<[CardPadding, string]>([
    ['none', 'gap-0 p-0'],
    ['sm', 'gap-3 p-3.5'],
    ['md', 'gap-4 p-5'],
    ['lg', 'gap-5 p-6 sm:p-8'],
  ])('applies padding classes and data-padding for padding=%s', (padding, paddingClasses) => {
    render(<Card data-testid="card" padding={padding} />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-padding')).toBe(padding);
    expect(card.className).toContain(paddingClasses);
  });

  it.each<CardSize>(['sm', 'md'])('propagates size=%s to sub-parts', (size) => {
    render(
      <Card data-testid="card" size={size}>
        <CardHeader data-testid="header">Title</CardHeader>
        <CardBody data-testid="body">Body</CardBody>
        <CardFooter data-testid="footer">Footer</CardFooter>
      </Card>,
    );
    expect(screen.getByTestId('card').getAttribute('data-size')).toBe(size);
    expect(screen.getByTestId('header').getAttribute('data-size')).toBe(size);
    expect(screen.getByTestId('body').getAttribute('data-size')).toBe(size);
    expect(screen.getByTestId('footer').getAttribute('data-size')).toBe(size);
  });

  it('allows per-part size override, className pass-through, and ref forwarding', () => {
    const cardRef = createRef<HTMLDivElement>();
    const headerRef = createRef<HTMLDivElement>();
    const bodyRef = createRef<HTMLDivElement>();
    const footerRef = createRef<HTMLDivElement>();

    render(
      <Card ref={cardRef} variant="default" size="md" className="c-root">
        <CardHeader ref={headerRef} size="sm" className="c-head">
          Header
        </CardHeader>
        <CardBody ref={bodyRef} size="sm" className="c-body">
          Body
        </CardBody>
        <CardFooter ref={footerRef} size="sm" className="c-foot">
          Footer
        </CardFooter>
      </Card>,
    );

    expect(cardRef.current?.className).toContain('c-root');
    expect(headerRef.current?.getAttribute('data-size')).toBe('sm');
    expect(headerRef.current?.className).toContain('c-head');
    expect(bodyRef.current?.getAttribute('data-size')).toBe('sm');
    expect(bodyRef.current?.className).toContain('c-body');
    expect(footerRef.current?.getAttribute('data-size')).toBe('sm');
    expect(footerRef.current?.className).toContain('c-foot');
  });
});
