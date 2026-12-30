import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { EmptyState, type EmptyStateVariant } from './EmptyState';

afterEach(cleanup);

describe('EmptyState', () => {
  it('renders vertical dashed defaults with md size and no status role', () => {
    render(
      <EmptyState
        data-testid="empty"
        title="No builds yet"
        description="Start a build to see progress here."
      />,
    );
    const el = screen.getByTestId('empty');
    expect(el.getAttribute('data-variant')).toBe('dashed');
    expect(el.getAttribute('data-size')).toBe('md');
    expect(el.getAttribute('data-layout')).toBe('vertical');
    expect(el.getAttribute('role')).toBeNull();
    expect(el.getAttribute('data-live')).toBeNull();
    expect(screen.getByText('No builds yet')).toBeTruthy();
    expect(screen.getByText('Start a build to see progress here.')).toBeTruthy();
  });

  it.each<[EmptyStateVariant, string]>([
    ['dashed', 'vertical'],
    ['inline', 'horizontal'],
  ])('maps variant=%s default layout to %s', (variant, expectedLayout) => {
    render(<EmptyState data-testid="empty" variant={variant} title="Nothing here" />);
    const el = screen.getByTestId('empty');
    expect(el.getAttribute('data-variant')).toBe(variant);
    expect(el.getAttribute('data-layout')).toBe(expectedLayout);
  });

  it('omits empty wrapper divs for null, boolean, and empty-string slots while rendering 0', () => {
    render(
      <EmptyState
        data-testid="empty"
        icon={false}
        title={0}
        description=""
        action={null}
      >
        {false}
      </EmptyState>,
    );
    const el = screen.getByTestId('empty');
    expect(el.textContent).toBe('0');
    expect(el.children).toHaveLength(1);
    expect(el.firstElementChild?.children).toHaveLength(1);
  });

  it('adds role="status" when live is true and allows explicit role override', () => {
    const { rerender } = render(<EmptyState live title="No matching results" />);
    const liveEl = screen.getByRole('status');
    expect(liveEl.getAttribute('data-live')).toBe('true');

    rerender(
      <EmptyState live role="region" aria-label="Filter state" title="No matching results" />,
    );
    expect(screen.getByRole('region', { name: 'Filter state' })).toBeTruthy();
  });

  it('renders optional icon, pulse dot, action, children, ref, and custom className', () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = render(
      <EmptyState
        ref={ref}
        variant="dashed"
        layout="horizontal"
        pulse
        icon={<svg data-testid="icon" />}
        title="Listening"
        description="No active events."
        action={<button type="button">Refresh</button>}
        className="custom-empty"
      >
        <span>Extra hint</span>
      </EmptyState>,
    );

    expect(ref.current?.className).toContain('custom-empty');
    expect(ref.current?.getAttribute('data-layout')).toBe('horizontal');
    expect(container.querySelector('[data-slot="pulse-dot"]')).toBeTruthy();
    expect(container.querySelector('[data-slot="pulse-dot"]')?.className).toContain(
      'motion-reduce:animate-none',
    );
    expect(screen.getByTestId('icon')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeTruthy();
    expect(screen.getByText('Extra hint')).toBeTruthy();
  });

  it('renders minimal vertical and horizontal variants with only pulse or only action', () => {
    const { container, rerender } = render(<EmptyState data-testid="empty" pulse />);
    expect(container.querySelector('[data-slot="pulse-dot"]')).toBeTruthy();
    expect(screen.getByTestId('empty').textContent).toBe('');

    rerender(
      <EmptyState
        data-testid="empty"
        variant="inline"
        action={<button type="button">Create</button>}
      />,
    );
    expect(screen.getByRole('button', { name: 'Create' })).toBeTruthy();
  });

  it('defaults to default tone and applies danger styling for dashed and inline variants', () => {
    const { container, rerender } = render(
      <EmptyState
        data-testid="empty"
        icon={<svg data-testid="icon" />}
        pulse
        title="Failed to load"
        description="Retry in a moment."
      />,
    );
    const defaultEl = screen.getByTestId('empty');
    expect(defaultEl.getAttribute('data-tone')).toBe('default');
    expect(defaultEl.className).not.toContain('border-danger-border');
    expect(screen.getByText('Failed to load').className).toContain('text-ink');
    expect(container.querySelector('[data-slot="pulse-dot"]')?.getAttribute('data-tone')).toBe(
      'accent',
    );

    rerender(
      <EmptyState
        data-testid="empty"
        tone="danger"
        icon={<svg data-testid="icon" />}
        pulse
        title="Failed to load"
        description="Retry in a moment."
      />,
    );
    const dangerDashed = screen.getByTestId('empty');
    expect(dangerDashed.getAttribute('data-tone')).toBe('danger');
    expect(dangerDashed.className).toContain('border-danger-border');
    expect(dangerDashed.className).toContain('bg-danger-soft');
    expect(screen.getByText('Failed to load').className).toContain('text-danger');
    expect(screen.getByTestId('icon').parentElement?.parentElement?.className).toContain(
      'text-danger',
    );
    expect(container.querySelector('[data-slot="pulse-dot"]')?.getAttribute('data-tone')).toBe(
      'danger',
    );

    rerender(
      <EmptyState
        data-testid="empty"
        variant="inline"
        tone="danger"
        icon={<svg data-testid="icon" />}
        title="Inline error"
      />,
    );
    const dangerInline = screen.getByTestId('empty');
    expect(dangerInline.getAttribute('data-tone')).toBe('danger');
    expect(dangerInline.className).toContain('border-transparent');
    expect(dangerInline.className).toContain('bg-transparent');
    expect(screen.getByText('Inline error').className).toContain('text-danger');
  });
});
