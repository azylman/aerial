import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  type CardPadding,
  type CardTone,
} from './Card';

afterEach(cleanup);

describe('Card', () => {
  it('renders defaults with default variant, default padding, and default tone', () => {
    render(<Card data-testid="card">Plain content</Card>);
    const card = screen.getByTestId('card');
    expect(card.getAttribute('data-variant')).toBe('default');
    expect(card.getAttribute('data-padding')).toBe('default');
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
    ['accent', 'hover:border-accent-border'],
    ['ok', 'hover:border-ok-border'],
    ['info', 'hover:border-info-border'],
    ['warn', 'hover:border-warn-border'],
    ['danger', 'hover:border-danger-border'],
  ])('preserves tone hover border when interactive and tone=%s', (tone, hoverClass) => {
    render(<Card data-testid="card" interactive tone={tone} />);
    const card = screen.getByTestId('card');
    expect(card.className).toContain(hoverClass);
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

  it('forwards className and refs to Card and sub-parts', () => {
    const cardRef = createRef<HTMLDivElement>();
    const headerRef = createRef<HTMLDivElement>();
    const bodyRef = createRef<HTMLDivElement>();
    const footerRef = createRef<HTMLDivElement>();

    render(
      <Card ref={cardRef} variant="default" className="c-root">
        <CardHeader ref={headerRef} className="c-head">
          Header
        </CardHeader>
        <CardBody ref={bodyRef} className="c-body">
          Body
        </CardBody>
        <CardFooter ref={footerRef} className="c-foot">
          Footer
        </CardFooter>
      </Card>,
    );

    expect(cardRef.current?.className).toContain('c-root');
    expect(headerRef.current?.className).toContain('c-head');
    expect(bodyRef.current?.className).toContain('c-body');
    expect(footerRef.current?.className).toContain('c-foot');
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

  it.each<[CardTone, string]>([
    ['default', 'enabled:hover:border-accent-border'],
    ['accent', 'enabled:hover:border-accent-border'],
    ['ok', 'enabled:hover:border-ok-border'],
    ['info', 'enabled:hover:border-info-border'],
    ['warn', 'enabled:hover:border-warn-border'],
    ['danger', 'enabled:hover:border-danger-border'],
  ])(
    'applies disabled styling and enabled-only hover border on native button render for tone=%s',
    (tone, hoverClass) => {
      render(
        <Card
          interactive
          tone={tone}
          render={<button type="button" disabled />}
        >
          Disabled action
        </Card>,
      );
      const button = screen.getByRole('button', { name: 'Disabled action' });
      expect((button as HTMLButtonElement).disabled).toBe(true);
      expect(button.className).toContain('disabled:cursor-not-allowed');
      expect(button.className).toContain('disabled:opacity-55');
      expect(button.className).toContain(hoverClass);
      expect(button.className.split(/\s+/)).not.toContain(hoverClass.replace(/^enabled:/, ''));
    },
  );
});
