import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Card, type CardPadding } from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with default variant and default padding', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('default');
    expect(card.getAttribute('data-padding')).toBe('default');
    expect(card.getAttribute('data-interactive')).toBeNull();
    expect(card.getAttribute('data-selected')).toBeNull();
    expect(card.textContent).toBe('Plain content');
  });

  it('applies interactive transition and hover border classes when interactive is true', () => {
    render(<Card data-testid="card" interactive />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-interactive')).toBe('true');
    expect(card.className).toContain('transition-[border-color,box-shadow]');
    expect(card.className).toContain('motion-reduce:transition-none');
    expect(card.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(card.className).toContain('hover:border-accent-border');
  });

  it('applies selected border and ring classes with solid surface classes on default', () => {
    render(<Card data-testid="card" variant="default" selected />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-selected')).toBe('true');
    expect(card.className).toContain('border-accent');
    expect(card.className).toContain('ring-1');
    expect(card.className).toContain('ring-accent');
    expect(card.className).toContain('shadow-none');
  });

  it('applies border-border, bg-surface, and shadow-none on variant=default', () => {
    render(<Card data-testid="card" variant="default" />);
    const card = screen.getByTestId('card');
    expect(card.className).toContain('border-border');
    expect(card.className).toContain('bg-surface');
    expect(card.className).toContain('shadow-none');
  });

  it.each([
    ['default', 'bg-surface'],
    ['recessed', 'bg-canvas'],
  ] as const)('applies canonical surface class for variant=%s', (variant, bgClass) => {
    render(<Card data-testid="card" variant={variant} />);
    expect(screen.getByTestId('card').className).toContain(bgClass);
  });

  it.each<[CardPadding, string]>([
    ['none', 'gap-0 p-0'],
    ['default', 'gap-4 p-5'],
  ])('applies padding classes and data-padding for padding=%s', (padding, paddingClasses) => {
    render(<Card data-testid="card" padding={padding} />);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-padding')).toBe(padding);
    expect(card.className).toContain(paddingClasses);
  });

  it('forwards className and ref to Card', () => {
    const cardRef = createRef<HTMLDivElement>();

    render(
      <Card ref={cardRef} variant="default" className="c-root">
        Content
      </Card>,
    );

    expect(cardRef.current?.className).toContain('c-root');
  });

  it('supports polymorphic render prop for native buttons, links, and generic elements', () => {
    const onClick = vi.fn();
    const buttonRef = createRef<HTMLButtonElement>();
    render(
      <>
        <Card
          interactive
          padding="none"
          render={<button ref={buttonRef} type="button" onClick={onClick} className="btn-inner" />}
          className="btn-outer"
        >
          Open build
        </Card>
        <Card render={<a href="/builds/1" />}>Build link</Card>
        <Card data-testid="section-card" render={<section />}>
          Section card
        </Card>
      </>,
    );

    const button = screen.getByRole('button', { name: 'Open build' });
    expect(button.tagName).toBe('BUTTON');
    expect(button.getAttribute('type')).toBe('button');
    expect(buttonRef.current).toBe(button);
    expect(button.className).toContain('btn-inner');
    expect(button.className).toContain('btn-outer');
    expect(button.className).toContain('cursor-pointer');
    expect(button.className).toContain('text-left');
    expect(button.className).toContain('focus-visible:ring-2');
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);

    const link = screen.getByRole('link', { name: 'Build link' });
    expect(link.tagName).toBe('A');
    expect(link.getAttribute('href')).toBe('/builds/1');
    expect(link.className).toContain('cursor-pointer');
    expect(link.className).toContain('focus-visible:ring-2');

    const section = screen.getByTestId('section-card');
    expect(section.tagName).toBe('SECTION');
    expect(section.className).not.toContain('cursor-pointer');
  });

  it('preserves render element children when Card children is omitted', () => {
    render(<Card render={<a href="/docs">Docs</a>} />);
    const link = screen.getByRole('link', { name: 'Docs' });
    expect(link.textContent).toBe('Docs');
  });

  it('applies disabled styling and enabled-only hover border on native button render', () => {
    render(
      <Card interactive render={<button type="button" disabled />}>
        Disabled action
      </Card>,
    );
    const button = screen.getByRole('button', { name: 'Disabled action' });
    expect((button as HTMLButtonElement).disabled).toBe(true);
    expect(button.className).toContain('disabled:cursor-not-allowed');
    expect(button.className).toContain('disabled:opacity-50');
    expect(button.className).toContain('enabled:hover:border-accent-border');
    expect(button.className.split(/\s+/)).not.toContain('hover:border-accent-border');
  });

  it('renders composable Header, Title, Description, Body, and Footer subcomponents with forwarded refs and classNames', () => {
    const headerRef = createRef<HTMLDivElement>();
    const titleRef = createRef<HTMLDivElement>();
    const descRef = createRef<HTMLDivElement>();
    const bodyRef = createRef<HTMLDivElement>();
    const footerRef = createRef<HTMLDivElement>();

    render(
      <Card data-testid="composed-card">
        <Card.Header ref={headerRef} className="c-header">
          <div>
            <Card.Title ref={titleRef} className="c-title">
              Cluster Status
            </Card.Title>
            <Card.Description ref={descRef} className="c-desc">
              Live node health summary
            </Card.Description>
          </div>
        </Card.Header>
        <Card.Body ref={bodyRef} className="c-body">
          All nodes healthy
        </Card.Body>
        <Card.Footer ref={footerRef} className="c-footer">
          <button type="button">Refresh</button>
        </Card.Footer>
      </Card>,
    );

    expect(headerRef.current?.getAttribute('data-slot')).toBe('card-header');
    expect(headerRef.current?.className).toContain('border-b');
    expect(headerRef.current?.className).toContain('border-border');
    expect(headerRef.current?.className).toContain('pb-3');
    expect(headerRef.current?.className).toContain('c-header');

    expect(titleRef.current?.getAttribute('data-slot')).toBe('card-title');
    expect(titleRef.current?.className).toContain('text-sm');
    expect(titleRef.current?.className).toContain('font-semibold');
    expect(titleRef.current?.className).toContain('leading-5');
    expect(titleRef.current?.className).toContain('text-ink');
    expect(titleRef.current?.className).toContain('c-title');

    expect(descRef.current?.getAttribute('data-slot')).toBe('card-description');
    expect(descRef.current?.className).toContain('text-xs');
    expect(descRef.current?.className).toContain('leading-5');
    expect(descRef.current?.className).toContain('text-ink-muted');
    expect(descRef.current?.className).toContain('c-desc');

    expect(bodyRef.current?.getAttribute('data-slot')).toBe('card-body');
    expect(bodyRef.current?.className).toContain('min-w-0');
    expect(bodyRef.current?.className).toContain('flex-1');
    expect(bodyRef.current?.className).toContain('c-body');

    expect(footerRef.current?.getAttribute('data-slot')).toBe('card-footer');
    expect(footerRef.current?.className).toContain('justify-end');
    expect(footerRef.current?.className).toContain('border-t');
    expect(footerRef.current?.className).toContain('border-border');
    expect(footerRef.current?.className).toContain('pt-3');
    expect(footerRef.current?.className).toContain('c-footer');
  });
});
