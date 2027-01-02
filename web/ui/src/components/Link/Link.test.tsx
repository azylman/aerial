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
    expect(el.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(el.className).not.toContain('duration-150');
    expect(el.className).toContain('custom-link');
  });

  it('supports subtle variant and preserves active/aria-current', () => {
    render(
      <>
        <Link href="/about" variant="subtle">
          About
        </Link>
        <Link href="/settings" variant="subtle" active>
          Settings
        </Link>
        <Link href="/wizard" variant="subtle" active aria-current="step">
          Wizard
        </Link>
      </>,
    );
    const subtle = screen.getByRole('link', { name: 'About' });
    expect(subtle.getAttribute('data-variant')).toBe('subtle');
    expect(subtle.getAttribute('data-active')).toBeNull();
    expect(subtle.getAttribute('aria-current')).toBeNull();
    expect(subtle.className).toContain('text-ink-muted');

    const settings = screen.getByRole('link', { name: 'Settings' });
    expect(settings.getAttribute('data-active')).toBe('true');
    expect(settings.getAttribute('aria-current')).toBe('page');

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
