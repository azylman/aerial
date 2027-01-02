import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Banner, type BannerTone } from './Banner';

afterEach(cleanup);

describe('Banner', () => {
  it('renders info defaults with status role', () => {
    render(<Banner>Update available</Banner>);
    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-tone')).toBe('info');
    expect(banner.textContent).toContain('Update available');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it.each<[BannerTone, string]>([
    ['accent', 'status'],
    ['info', 'status'],
    ['ok', 'status'],
    ['warn', 'status'],
    ['danger', 'alert'],
  ])('maps tone=%s to role=%s', (tone, expectedRole) => {
    render(<Banner tone={tone}>{tone} message</Banner>);
    const banner = screen.getByRole(expectedRole);
    expect(banner.getAttribute('data-tone')).toBe(tone);
  });

  it('allows overriding default role on warn banners', () => {
    render(
      <Banner tone="warn" role="alert">
        Urgent warning
      </Banner>,
    );
    const banner = screen.getByRole('alert');
    expect(banner.getAttribute('data-tone')).toBe('warn');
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
    expect(dismissButton.getAttribute('data-touch-target')).toBe('true');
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

  it('supports custom icon slot and icon={null} to hide the icon', () => {
    const { rerender } = render(
      <Banner tone="accent" icon={<span data-testid="custom-icon">*</span>}>
        Working on it
      </Banner>,
    );
    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-tone')).toBe('accent');
    expect(screen.getByTestId('custom-icon')).toBeTruthy();
    expect(banner.querySelector('svg')).toBeNull();

    rerender(
      <Banner tone="info" icon={null}>
        No icon
      </Banner>,
    );
    const noIconBanner = screen.getByRole('status');
    expect(noIconBanner.querySelector('svg')).toBeNull();
    expect(screen.queryByTestId('custom-icon')).toBeNull();
  });
});
