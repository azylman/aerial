import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  type CardAccentBar,
  type CardSize,
} from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with surface variant, md size, Obsidian radius, and no accent bar', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('surface');
    expect(card.getAttribute('data-size')).toBe('md');
    expect(card.getAttribute('data-accent-bar')).toBeNull();
    expect(card.className).toContain('rounded-[14px]');
    expect(card.className).toContain('overflow-hidden');
    expect(card.className).toContain('shadow-[var(--ae-card-shadow)]');
    expect(card.querySelector('[aria-hidden="true"]')).toBeNull();
    expect(card.textContent).toBe('Plain content');
  });

  it('uses card shadow on elevated and preserves frosted styling on glass', () => {
    render(
      <>
        <Card data-testid="elevated" variant="elevated">
          Elevated
        </Card>
        <Card data-testid="glass" variant="glass">
          Glass
        </Card>
      </>,
    );
    expect(screen.getByTestId('elevated').className).toContain('shadow-[var(--ae-card-shadow)]');
    const glassClass = screen.getByTestId('glass').className;
    expect(glassClass).toContain('backdrop-blur-md');
    expect(glassClass).toContain('bg-[var(--ae-glass-card)]');
    expect(glassClass).not.toContain('--ae-card-shadow');
  });

  it.each<CardAccentBar>(['ok', 'info', 'warn', 'danger', 'accent'])(
    'renders flush 2.5px top accent bar for accentBar=%s',
    (tone) => {
      render(
        <Card data-testid="card" accentBar={tone}>
          Metric
        </Card>,
      );
      const card = screen.getByTestId('card');
      expect(card.getAttribute('data-accent-bar')).toBe(tone);
      const bar = card.querySelector('[aria-hidden="true"]');
      expect(bar).not.toBeNull();
      expect(bar?.className).toContain('absolute');
      expect(bar?.className).toContain('inset-x-0');
      expect(bar?.className).toContain('top-0');
      expect(bar?.className).toContain('h-[2.5px]');
      expect(bar?.className).toContain(`bg-${tone}`);
    },
  );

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
