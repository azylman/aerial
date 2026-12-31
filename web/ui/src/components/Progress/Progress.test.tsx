import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Progress } from './Progress';

afterEach(cleanup);

describe('Progress', () => {
  it('renders determinate progress with default md size and accent tone', () => {
    render(
      <Progress.Root value={65} className="prog-root">
        <div className="flex items-center justify-between">
          <Progress.Label className="prog-label">Uploading build</Progress.Label>
          <Progress.Value className="prog-value" />
        </div>
        <Progress.Track className="prog-track">
          <Progress.Indicator className="prog-indicator" />
        </Progress.Track>
      </Progress.Root>,
    );

    const bar = screen.getByRole('progressbar', { name: 'Uploading build' });
    expect(bar.getAttribute('aria-valuenow')).toBe('65');
    expect(bar.getAttribute('data-size')).toBe('md');
    expect(bar.getAttribute('data-tone')).toBe('accent');
    expect(bar.className).toContain('prog-root');
    expect(screen.getByText('65%').className).toContain('prog-value');

    const track = document.querySelector('.prog-track');
    const indicator = document.querySelector('.prog-indicator');
    expect(track?.getAttribute('data-size')).toBe('md');
    expect(indicator?.getAttribute('data-tone')).toBe('accent');
    expect(indicator?.hasAttribute('data-indeterminate')).toBe(false);
    expect(indicator?.hasAttribute('data-active')).toBe(true);
    expect(indicator?.className).toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-pulse-halo')).not.toBeNull();
    expect(indicator?.querySelector('.ae-progress-pulse-sheen')).not.toBeNull();
    expect(indicator?.querySelector('.ae-progress-shimmer-beam')).not.toBeNull();
  });

  it('stops active pulse and shimmer at 0% and 100%', () => {
    const { rerender } = render(
      <Progress.Root value={0}>
        <Progress.Label>Queued</Progress.Label>
        <Progress.Track>
          <Progress.Indicator className="prog-rest" />
        </Progress.Track>
      </Progress.Root>,
    );

    let indicator = document.querySelector('.prog-rest');
    expect(indicator?.hasAttribute('data-active')).toBe(false);
    expect(indicator?.className).not.toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-shimmer-beam')).toBeNull();

    rerender(
      <Progress.Root value={100}>
        <Progress.Label>Done</Progress.Label>
        <Progress.Track>
          <Progress.Indicator className="prog-rest" />
        </Progress.Track>
      </Progress.Root>,
    );

    indicator = document.querySelector('.prog-rest');
    expect(indicator?.hasAttribute('data-active')).toBe(false);
    expect(indicator?.className).not.toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-pulse-halo')).toBeNull();
  });

  it('disables active pulse and shimmer when active={false} on a determinate bar', () => {
    render(
      <Progress.Root value={85} active={false}>
        <Progress.Label>Degraded</Progress.Label>
        <Progress.Track>
          <Progress.Indicator className="prog-inactive" />
        </Progress.Track>
      </Progress.Root>,
    );

    const indicator = document.querySelector('.prog-inactive');
    expect(indicator?.hasAttribute('data-active')).toBe(false);
    expect(indicator?.className).not.toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-pulse-halo')).toBeNull();
    expect(indicator?.querySelector('.ae-progress-pulse-sheen')).toBeNull();
    expect(indicator?.querySelector('.ae-progress-shimmer-beam')).toBeNull();
  });

  it('supports indeterminate state', () => {
    render(
      <Progress.Root value={null} size="sm" tone="warn">
        <Progress.Label>Syncing state</Progress.Label>
        <Progress.Track>
          <Progress.Indicator
            className={(state) =>
              state.status === 'indeterminate' ? 'ind-active' : 'ind-det'
            }
          />
        </Progress.Track>
      </Progress.Root>,
    );

    const bar = screen.getByRole('progressbar', { name: 'Syncing state' });
    expect(bar.getAttribute('aria-valuenow')).toBeNull();
    expect(bar.hasAttribute('data-indeterminate')).toBe(true);
    expect(bar.getAttribute('data-size')).toBe('sm');
    expect(bar.getAttribute('data-tone')).toBe('warn');

    const indicator = document.querySelector('.ind-active');
    expect(indicator).not.toBeNull();
    expect(indicator?.hasAttribute('data-indeterminate')).toBe(true);
    expect(indicator?.className).toContain('data-[indeterminate]:ae-progress-indeterminate');
  });

  it('supports slot overrides and complete state callback className', () => {
    render(
      <Progress.Root
        value={100}
        className={(state) => (state.status === 'complete' ? 'prog-done' : 'prog-run')}
      >
        <Progress.Label>Deployment</Progress.Label>
        <Progress.Track size="sm" className="track-override">
          <Progress.Indicator tone="ok" className="ind-override" />
        </Progress.Track>
      </Progress.Root>,
    );

    const bar = screen.getByRole('progressbar', { name: 'Deployment' });
    expect(bar.className).toContain('prog-done');
    expect(bar.hasAttribute('data-complete')).toBe(true);
    expect(document.querySelector('.track-override')?.getAttribute('data-size')).toBe('sm');
    expect(document.querySelector('.ind-override')?.getAttribute('data-tone')).toBe('ok');
  });

  it('supports xs size and info tone across all progress class maps', () => {
    render(
      <Progress.Root value={50} size="xs" tone="info">
        <Progress.Label className="xs-label">Indexing</Progress.Label>
        <Progress.Value className="xs-value" />
        <Progress.Track className="xs-track">
          <Progress.Indicator className="xs-indicator" />
        </Progress.Track>
      </Progress.Root>,
    );

    const bar = screen.getByRole('progressbar', { name: 'Indexing' });
    expect(bar.getAttribute('data-size')).toBe('xs');
    expect(bar.getAttribute('data-tone')).toBe('info');
    expect(document.querySelector('.xs-label')?.className).toContain('text-[11px]');
    expect(document.querySelector('.xs-value')?.className).toContain('text-[11px]');
    expect(document.querySelector('.xs-track')?.className).toContain('h-1');

    const indicator = document.querySelector('.xs-indicator');
    expect(indicator?.className).toContain('bg-info');
    expect(indicator?.className).toContain('--ae-info-rgb');
    const halo = indicator?.querySelector('.ae-progress-pulse-halo');
    expect(halo?.className).toContain('--ae-info-rgb');
  });
});
