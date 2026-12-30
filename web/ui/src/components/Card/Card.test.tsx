import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  type CardSize,
  type CardTone,
} from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with default variant, md size, and default tone', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('default');
    expect(card.getAttribute('data-size')).toBe('md');
    expect(card.getAttribute('data-tone')).toBe('default');
    expect(card.getAttribute('data-interactive')).toBeNull();
    expect(card.getAttribute('data-selected')).toBeNull();
    expect(card.className).toContain('bg-[var(--ae-glass-card)]');
    expect(card.className).not.toContain('backdrop-blur-md');
    expect(card.textContent).toBe('Plain content');
  });

  it.each<[CardTone, string]>([
    ['accent', 'border-accent/45'],
    ['ok', 'border-ok/45'],
    ['info', 'border-info/45'],
    ['warn', 'border-warn/45'],
    ['danger', 'border-danger/55'],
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
    expect(card.className).toContain('hover:border-accent/50');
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

  it('applies selected border and ring classes with shadow-none on recessed', () => {
    render(<Card data-testid="card" variant="recessed" selected />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-selected')).toBe('true');
    expect(card.className).toContain('border-accent');
    expect(card.className).toContain('ring-1');
    expect(card.className).toContain('ring-accent');
    expect(card.className).toContain('shadow-none');
  });

  it.each([
    ['default', 'bg-[var(--ae-glass-card)]'],
    ['recessed', 'bg-canvas'],
  ] as const)('applies canonical surface class for variant=%s without backdrop blur', (variant, bgClass) => {
    render(<Card data-testid="card" variant={variant} />);
    const card = screen.getByTestId('card');
    expect(card.className).toContain(bgClass);
    expect(card.className).not.toContain('backdrop-blur-md');
    expect(card.className).not.toContain('bg-[image:var(--ae-surface-sheen)]');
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
      <Card ref={cardRef} variant="glass" size="md" className="c-root">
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
