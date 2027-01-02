import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Spinner } from './Spinner';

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
    expect(svg?.getAttribute('class')).toContain('[[data-motion=reduced]_&]:animate-none');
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

  it('infers status role from aria-label/aria-labelledby and ignores whitespace-only label', () => {
    render(
      <>
        <span id="spin-heading">Loading logs</span>
        <Spinner aria-labelledby="spin-heading" />
        <Spinner aria-label="Saving draft" />
        <Spinner data-testid="blank-spin" label="   " />
      </>,
    );

    expect(screen.getByRole('status', { name: 'Loading logs' }).getAttribute('aria-hidden')).toBeNull();
    expect(screen.getByRole('status', { name: 'Saving draft' }).getAttribute('aria-hidden')).toBeNull();
    const blank = screen.getByTestId('blank-spin');
    expect(blank.getAttribute('role')).toBeNull();
    expect(blank.getAttribute('aria-hidden')).toBe('true');
  });
});
