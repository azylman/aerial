import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Spinner, type SpinnerSize } from './Spinner';

afterEach(cleanup);

describe('Spinner', () => {
  it('renders a decorative md spinner by default with reduced-motion safeguard', () => {
    render(<Spinner data-testid="spinner" />);
    const el = screen.getByTestId('spinner');
    expect(el.getAttribute('data-size')).toBe('md');
    expect(el.getAttribute('aria-hidden')).toBe('true');
    expect(el.getAttribute('role')).toBeNull();
    const svg = el.querySelector('svg');
    expect(svg?.getAttribute('class')).toContain('animate-spin');
    expect(svg?.getAttribute('class')).toContain('motion-reduce:animate-none');
  });

  it.each<SpinnerSize>(['xs', 'sm', 'md', 'lg'])('supports size=%s', (size) => {
    render(<Spinner data-testid="spinner" size={size} />);
    expect(screen.getByTestId('spinner').getAttribute('data-size')).toBe(size);
  });

  it('renders role="status" with sr-only label by default when label is provided', () => {
    const ref = createRef<HTMLSpanElement>();
    render(<Spinner ref={ref} label="Saving changes" className="text-accent" />);
    const status = screen.getByRole('status');
    expect(ref.current).toBe(status);
    expect(status.getAttribute('aria-hidden')).toBeNull();
    expect(status.className).toContain('text-accent');
    expect(screen.getByText('Saving changes').className).toContain('sr-only');
  });

  it('renders a visible label when srOnly is false', () => {
    render(<Spinner size="sm" label="Syncing..." srOnly={false} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('Syncing...');
    expect(screen.getByText('Syncing...').className).toBe('');
  });

  it('allows explicit role override', () => {
    render(<Spinner role="status" aria-label="Loading stream" />);
    const status = screen.getByRole('status', { name: 'Loading stream' });
    expect(status.getAttribute('aria-hidden')).toBeNull();
  });
});
