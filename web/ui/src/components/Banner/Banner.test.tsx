import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Banner, type BannerSize, type BannerTone } from './Banner';

afterEach(cleanup);

describe('Banner', () => {
  it('renders info defaults with status role and md size', () => {
    render(<Banner>Update available</Banner>);
    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-tone')).toBe('info');
    expect(banner.getAttribute('data-size')).toBe('md');
    expect(banner.textContent).toContain('Update available');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it.each<[BannerTone, string]>([
    ['info', 'status'],
    ['ok', 'status'],
    ['warn', 'alert'],
    ['danger', 'alert'],
  ])('maps tone=%s to role=%s', (tone, expectedRole) => {
    render(<Banner tone={tone}>{tone} message</Banner>);
    const banner = screen.getByRole(expectedRole);
    expect(banner.getAttribute('data-tone')).toBe(tone);
  });

  it.each<BannerSize>(['sm', 'md'])('supports size=%s', (size) => {
    render(<Banner size={size}>Sized banner</Banner>);
    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-size')).toBe(size);
  });

  it('renders optional title, action slot, and dismiss button', () => {
    const onDismiss = vi.fn();
    render(
      <Banner
        tone="warn"
        title="Heads up"
        action={<button type="button">Retry</button>}
        onDismiss={onDismiss}
        dismissLabel="Close warning"
      >
        Sync is retrying in the background.
      </Banner>,
    );

    expect(screen.getByText('Heads up')).toBeTruthy();
    expect(screen.getByText('Sync is retrying in the background.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();

    const dismissButton = screen.getByRole('button', { name: 'Close warning' });
    fireEvent.click(dismissButton);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('renders title-only and action-only variants with custom role, ref, and className', () => {
    const ref = createRef<HTMLDivElement>();
    const { rerender } = render(
      <Banner ref={ref} role="region" title="Only title" className="custom-banner" />,
    );
    const banner = screen.getByRole('region');
    expect(ref.current).toBe(banner);
    expect(banner.className).toContain('custom-banner');
    expect(screen.getByText('Only title')).toBeTruthy();

    rerender(
      <Banner tone="danger" onDismiss={vi.fn()}>
        Dismissable error
      </Banner>,
    );
    expect(screen.getByRole('button', { name: 'Dismiss notification' })).toBeTruthy();
  });
});
