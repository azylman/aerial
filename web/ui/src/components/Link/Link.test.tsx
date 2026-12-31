import { cleanup, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Link } from './Link';

afterEach(cleanup);

describe('Link', () => {
  it('renders default variant with ref and custom className', () => {
    const ref = createRef<HTMLAnchorElement>();
    render(
      <Link ref={ref} href="/docs" className="custom-link">
        Documentation
      </Link>,
    );
    const el = screen.getByRole('link', { name: 'Documentation' });
    expect(ref.current).toBe(el);
    expect(el.getAttribute('href')).toBe('/docs');
    expect(el.getAttribute('data-slot')).toBe('link');
    expect(el.getAttribute('data-variant')).toBe('default');
    expect(el.getAttribute('data-active')).toBeNull();
    expect(el.getAttribute('data-external')).toBeNull();
    expect(el.getAttribute('target')).toBeNull();
    expect(el.getAttribute('rel')).toBeNull();
    expect(el.className).toContain('text-accent');
    expect(el.className).toContain('custom-link');
  });

  it('supports subtle and skip variants', () => {
    render(
      <>
        <Link href="/about" variant="subtle">
          About
        </Link>
        <Link href="#main" variant="skip">
          Skip to content
        </Link>
      </>,
    );
    const subtle = screen.getByRole('link', { name: 'About' });
    expect(subtle.getAttribute('data-variant')).toBe('subtle');
    expect(subtle.className).toContain('text-ink-muted');

    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip.getAttribute('data-variant')).toBe('skip');
    expect(skip.className).toContain('sr-only');
    expect(skip.className).toContain('focus:not-sr-only');
  });

  it('supports nav variant with active and inactive states and preserves explicit aria-current', () => {
    render(
      <>
        <Link href="/home" variant="nav">
          Home
        </Link>
        <Link href="/settings" variant="nav" active>
          Settings
        </Link>
        <Link href="/wizard" variant="nav" active aria-current="step">
          Wizard
        </Link>
      </>,
    );
    const home = screen.getByRole('link', { name: 'Home' });
    expect(home.getAttribute('data-active')).toBeNull();
    expect(home.getAttribute('aria-current')).toBeNull();
    expect(home.className).toContain('text-ink-muted');

    const settings = screen.getByRole('link', { name: 'Settings' });
    expect(settings.getAttribute('data-active')).toBe('true');
    expect(settings.getAttribute('aria-current')).toBe('page');
    expect(settings.className).toContain('bg-accent-soft');
    expect(settings.className).toContain('text-accent');

    const wizard = screen.getByRole('link', { name: 'Wizard' });
    expect(wizard.getAttribute('aria-current')).toBe('step');
  });

  it('supports stretched variant for full-card links without inner underline or inner focus ring', () => {
    render(
      <Link href="/service" variant="stretched">
        Service Card
      </Link>,
    );
    const stretched = screen.getByRole('link', { name: 'Service Card' });
    expect(stretched.getAttribute('data-variant')).toBe('stretched');
    expect(stretched.className).toContain('no-underline');
    expect(stretched.className).not.toContain('hover:underline');
    expect(stretched.className).toContain('after:absolute');
    expect(stretched.className).toContain('focus-visible:after:ring-2');
    expect(stretched.className).not.toContain('focus-visible:ring-2');
  });

  it('sets target and merges rel tokens for external links', () => {
    render(
      <>
        <Link href="https://example.com" external>
          External
        </Link>
        <Link href="https://example.org" external target="_self" rel="nofollow noopener">
          Custom External
        </Link>
      </>,
    );
    const external = screen.getByRole('link', { name: 'External' });
    expect(external.getAttribute('data-external')).toBe('true');
    expect(external.getAttribute('target')).toBe('_blank');
    expect(external.getAttribute('rel')).toBe('noopener noreferrer');

    const custom = screen.getByRole('link', { name: 'Custom External' });
    expect(custom.getAttribute('target')).toBe('_self');
    expect(custom.getAttribute('rel')).toBe('nofollow noopener noreferrer');
  });
});
