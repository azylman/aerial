import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Progress } from './Progress';

afterEach(cleanup);

describe('Progress', () => {
  it('renders static determinate progress by default with md size and accent tone', () => {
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
    expect(indicator?.hasAttribute('data-active')).toBe(false);
    expect(indicator?.className).not.toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-pulse-halo')).toBeNull();
    expect(indicator?.querySelector('.ae-progress-pulse-sheen')).toBeNull();
    expect(indicator?.querySelector('.ae-progress-shimmer-beam')).toBeNull();
  });

  it('enables active pulse and shimmer when active is true on a determinate bar', () => {
    render(
      <Progress.Root value={65} active>
        <Progress.Label>Active build</Progress.Label>
        <Progress.Track>
          <Progress.Indicator className="prog-active" />
        </Progress.Track>
      </Progress.Root>,
    );

    const indicator = document.querySelector('.prog-active');
    expect(indicator?.hasAttribute('data-active')).toBe(true);
    expect(indicator?.className).toContain('ae-progress-active-pulse');
    expect(indicator?.querySelector('.ae-progress-pulse-halo')).not.toBeNull();
    expect(indicator?.querySelector('.ae-progress-pulse-sheen')).not.toBeNull();
    expect(indicator?.querySelector('.ae-progress-shimmer-beam')).not.toBeNull();
  });

  it('stops active pulse and shimmer at 0% and 100% even when active is true', () => {
    const { rerender } = render(
      <Progress.Root value={0} active>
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
      <Progress.Root value={100} active>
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

  it('supports sm size and info tone across all progress class maps', () => {
    render(
      <Progress.Root value={50} size="sm" tone="info" active>
        <Progress.Label className="sm-label">Indexing</Progress.Label>
        <Progress.Value className="sm-value" />
        <Progress.Track className="sm-track">
          <Progress.Indicator className="sm-indicator" />
        </Progress.Track>
      </Progress.Root>,
    );

    const bar = screen.getByRole('progressbar', { name: 'Indexing' });
    expect(bar.getAttribute('data-size')).toBe('sm');
    expect(bar.getAttribute('data-tone')).toBe('info');
    expect(document.querySelector('.sm-label')?.className).toContain('text-xs');
    expect(document.querySelector('.sm-value')?.className).toContain('text-xs');
    expect(document.querySelector('.sm-track')?.className).toContain('h-1.5');

    const indicator = document.querySelector('.sm-indicator');
    expect(indicator?.className).toContain('bg-info');
    expect(indicator?.className).toContain('--ae-info-rgb');
    expect(indicator?.className).toContain('[[data-motion=reduced]_&]:animate-none');
    expect(indicator?.className).toContain('[[data-motion=reduced]_&]:transition-none');
    const halo = indicator?.querySelector('.ae-progress-pulse-halo');
    expect(halo?.className).toContain('--ae-info-rgb');
  });
});
