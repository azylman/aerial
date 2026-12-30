import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Meter } from './Meter';

afterEach(cleanup);

describe('Meter', () => {
  it('renders static capacity meter with default md size and accent tone', () => {
    render(
      <Meter.Root value={64} className="meter-root">
        <div className="flex items-center justify-between">
          <Meter.Label className="meter-label">Memory usage</Meter.Label>
          <Meter.Value className="meter-value" />
        </div>
        <Meter.Track className="meter-track">
          <Meter.Indicator className="meter-indicator" />
        </Meter.Track>
      </Meter.Root>,
    );

    const meter = screen.getByRole('meter', { name: 'Memory usage' });
    expect(meter.getAttribute('aria-valuenow')).toBe('64');
    expect(meter.getAttribute('data-size')).toBe('md');
    expect(meter.getAttribute('data-tone')).toBe('accent');
    expect(meter.className).toContain('meter-root');
    expect(screen.getByText('64%').className).toContain('meter-value');

    const track = document.querySelector('.meter-track');
    const indicator = document.querySelector('.meter-indicator');
    expect(track?.getAttribute('data-size')).toBe('md');
    expect(indicator?.getAttribute('data-tone')).toBe('accent');
    expect(indicator?.className).toContain('shadow-[var(--ae-control-fill-rim)]');
    expect(indicator?.className).not.toContain('animate-');
  });

  it('supports custom min/max range, sm size, tone overrides, and callback className', () => {
    render(
      <Meter.Root
        value={880}
        min={0}
        max={1000}
        size="sm"
        tone="danger"
        className={() => 'meter-cb-root'}
      >
        <Meter.Label className={() => 'meter-cb-label'}>NVMe storage</Meter.Label>
        <Meter.Value className={() => 'meter-cb-value'} />
        <Meter.Track size="md" className={() => 'meter-cb-track'}>
          <Meter.Indicator tone="warn" className={() => 'meter-cb-indicator'} />
        </Meter.Track>
      </Meter.Root>,
    );

    const meter = screen.getByRole('meter', { name: 'NVMe storage' });
    expect(meter.getAttribute('aria-valuenow')).toBe('880');
    expect(meter.getAttribute('aria-valuemax')).toBe('1000');
    expect(meter.getAttribute('data-size')).toBe('sm');
    expect(meter.getAttribute('data-tone')).toBe('danger');
    expect(meter.className).toContain('meter-cb-root');
    expect(document.querySelector('.meter-cb-label')).not.toBeNull();
    expect(document.querySelector('.meter-cb-value')).not.toBeNull();
    expect(document.querySelector('.meter-cb-track')?.getAttribute('data-size')).toBe('md');
    expect(document.querySelector('.meter-cb-indicator')?.getAttribute('data-tone')).toBe('warn');
  });
});
