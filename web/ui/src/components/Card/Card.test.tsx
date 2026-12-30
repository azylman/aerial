import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  type CardSize,
} from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with surface variant and md size', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('surface');
    expect(card.getAttribute('data-size')).toBe('md');
    expect(card.textContent).toBe('Plain content');
  });

  it.each([
    ['surface', true],
    ['elevated', true],
    ['glass', false],
    ['recessed', false],
  ] as const)('applies surface sheen for variant=%s: %s', (variant, sheen) => {
    render(<Card data-testid="card" variant={variant} />);
    expect(
      screen.getByTestId('card').className.includes('bg-[image:var(--ae-surface-sheen)]'),
    ).toBe(sheen);
  });

  it('renders recessed variant with flat canvas surface and no card shadow', () => {
    render(<Card data-testid="card" variant="recessed" />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('recessed');
    expect(card.className).toContain('bg-canvas');
    expect(card.className).toContain('shadow-none');
    expect(card.className).not.toContain('shadow-[var(--ae-card-shadow)]');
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
