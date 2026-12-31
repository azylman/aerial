import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Slider } from './Slider';

afterEach(cleanup);

describe('Slider', () => {
  it('renders label, value, track, indicator, and thumb with aria-valuetext and commits changes', () => {
    const onValueChange = vi.fn();
    const onValueCommitted = vi.fn();

    render(
      <Slider.Root
        defaultValue={40}
        min={0}
        max={100}
        step={5}
        onValueChange={onValueChange}
        onValueCommitted={onValueCommitted}
        className="custom-root"
      >
        <div className="flex items-center justify-between">
          <Slider.Label className="custom-label">Volume</Slider.Label>
          <Slider.Value className="custom-value" />
        </div>
        <Slider.Control className="custom-control">
          <Slider.Track className="custom-track">
            <Slider.Indicator className="custom-indicator" />
            <Slider.Thumb
              className="custom-thumb"
              getAriaValueText={(formatted) => `${formatted} percent`}
            />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>,
    );

    const slider = screen.getByRole('slider', { name: 'Volume' });
    expect(slider.getAttribute('aria-valuenow')).toBe('40');
    expect(slider.getAttribute('aria-valuetext')).toBe('40 percent');
    expect(document.querySelector('.custom-root')).not.toBeNull();
    expect(document.querySelector('.custom-label')).not.toBeNull();
    expect(document.querySelector('.custom-value')?.textContent).toBe('40');
    expect(document.querySelector('.custom-control')).not.toBeNull();
    expect(document.querySelector('.custom-track')).not.toBeNull();
    expect(document.querySelector('.custom-indicator')).not.toBeNull();
    expect(document.querySelector('.custom-thumb')).not.toBeNull();

    fireEvent.keyDown(slider, { key: 'ArrowRight' });
    expect(onValueChange).toHaveBeenCalledWith(45, expect.anything());
    expect(onValueCommitted).toHaveBeenCalledWith(45, expect.anything());
    expect(slider.getAttribute('aria-valuenow')).toBe('45');
  });

  it('supports disabled state, explicit aria-valuetext, and callback className branches', () => {
    render(
      <Slider.Root
        defaultValue={25}
        disabled
        className={(state) => (state.disabled ? 'root-disabled' : 'root-active')}
      >
        <Slider.Label className={(state) => (state.disabled ? 'label-disabled' : 'label-active')}>
          Brightness
        </Slider.Label>
        <Slider.Value className={(state) => (state.disabled ? 'value-disabled' : 'value-active')} />
        <Slider.Control
          className={(state) => (state.disabled ? 'control-disabled' : 'control-active')}
        >
          <Slider.Track
            className={(state) => (state.disabled ? 'track-disabled' : 'track-active')}
          >
            <Slider.Indicator
              className={(state) => (state.disabled ? 'indicator-disabled' : 'indicator-active')}
            />
            <Slider.Thumb
              aria-valuetext="Dim level"
              className={(state) => (state.disabled ? 'thumb-disabled' : 'thumb-active')}
            />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>,
    );

    const slider = screen.getByRole('slider', { name: 'Brightness' });
    expect(slider.getAttribute('aria-valuetext')).toBe('Dim level');
    expect(document.querySelector('.root-disabled')?.hasAttribute('data-disabled')).toBe(true);
    expect(document.querySelector('.label-disabled')).not.toBeNull();
    expect(document.querySelector('.value-disabled')).not.toBeNull();
    expect(document.querySelector('.control-disabled')).not.toBeNull();
    expect(document.querySelector('.track-disabled')).not.toBeNull();
    expect(document.querySelector('.indicator-disabled')).not.toBeNull();
    expect(document.querySelector('.thumb-disabled')).not.toBeNull();
  });

  it('propagates touch size tier via context and supports per-slot overrides', () => {
    render(
      <Slider.Root defaultValue={50} size="touch">
        <Slider.Label>Thermostat</Slider.Label>
        <Slider.Control className="touch-control">
          <Slider.Track className="touch-track">
            <Slider.Indicator />
            <Slider.Thumb className="touch-thumb" />
          </Slider.Track>
        </Slider.Control>
        <Slider.Control size="md" className="md-control">
          <Slider.Track size="md" className="md-track">
            <Slider.Indicator />
            <Slider.Thumb size="md" className="md-thumb" />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>,
    );

    const control = document.querySelector('.touch-control');
    const track = document.querySelector('.touch-track');
    const thumb = document.querySelector('.touch-thumb');
    expect(control?.getAttribute('data-size')).toBe('touch');
    expect(control?.className).toContain('min-h-12');
    expect(control?.className).toContain('py-4');
    expect(control?.className).toContain('[-webkit-tap-highlight-color:transparent]');
    expect(track?.getAttribute('data-size')).toBe('touch');
    expect(track?.className).toContain('h-3');
    expect(thumb?.getAttribute('data-size')).toBe('touch');
    expect(thumb?.className).toContain('h-7');
    expect(thumb?.className).toContain('w-10');
    expect(thumb?.className).toContain('[-webkit-tap-highlight-color:transparent]');

    expect(document.querySelector('.md-control')?.getAttribute('data-size')).toBe('md');
    expect(document.querySelector('.md-track')?.getAttribute('data-size')).toBe('md');
    expect(document.querySelector('.md-thumb')?.getAttribute('data-size')).toBe('md');
  });

  it('supports sm size tier and transparent track variant', () => {
    render(
      <Slider.Root defaultValue={35} size="sm">
        <Slider.Label>Sensitivity</Slider.Label>
        <Slider.Control className="sm-control">
          <Slider.Track variant="transparent" className="sm-track">
            <Slider.Indicator />
            <Slider.Thumb className="sm-thumb" />
          </Slider.Track>
        </Slider.Control>
        <Slider.Control className="default-track-control">
          <Slider.Track className="default-track">
            <Slider.Indicator />
            <Slider.Thumb />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>,
    );

    const control = document.querySelector('.sm-control');
    const track = document.querySelector('.sm-track');
    const thumb = document.querySelector('.sm-thumb');
    const defaultTrack = document.querySelector('.default-track');

    expect(control?.getAttribute('data-size')).toBe('sm');
    expect(control?.className).toContain('py-1.5');
    expect(track?.getAttribute('data-size')).toBe('sm');
    expect(track?.getAttribute('data-variant')).toBe('transparent');
    expect(track?.className).toContain('h-1.5');
    expect(track?.className).toContain('bg-transparent');
    expect(track?.className).not.toContain('bg-[var(--ae-control-well-bg)]');
    expect(track?.className).not.toContain('border-[var(--ae-control-well-border)]');
    expect(track?.className).not.toContain('shadow-[var(--ae-control-well-shadow)]');
    expect(thumb?.getAttribute('data-size')).toBe('sm');
    expect(thumb?.className).toContain('h-3.5');
    expect(thumb?.className).toContain('w-5');

    expect(defaultTrack?.getAttribute('data-variant')).toBe('default');
    expect(defaultTrack?.className).toContain('bg-[var(--ae-control-well-bg)]');
    expect(defaultTrack?.className).toContain('border-[var(--ae-control-well-border)]');
    expect(defaultTrack?.className).toContain('shadow-[var(--ae-control-well-shadow)]');
  });

  it('defaults to accent tone and supports danger tone on root, indicator, and thumb', () => {
    render(
      <>
        <Slider.Root defaultValue={50} className="accent-root">
          <Slider.Label>Default Accent</Slider.Label>
          <Slider.Control>
            <Slider.Track>
              <Slider.Indicator className="accent-indicator" />
              <Slider.Thumb className="accent-thumb" />
            </Slider.Track>
          </Slider.Control>
        </Slider.Root>
        <Slider.Root defaultValue={75} tone="danger" className="danger-root">
          <Slider.Label>Danger Limit</Slider.Label>
          <Slider.Control>
            <Slider.Track>
              <Slider.Indicator className="danger-indicator" />
              <Slider.Thumb className="danger-thumb" />
            </Slider.Track>
          </Slider.Control>
        </Slider.Root>
        <Slider.Root defaultValue={30} className="override-root">
          <Slider.Label>Override Indicator</Slider.Label>
          <Slider.Control>
            <Slider.Track>
              <Slider.Indicator tone="danger" className="override-indicator" />
              <Slider.Thumb className="override-thumb" />
            </Slider.Track>
          </Slider.Control>
        </Slider.Root>
      </>,
    );

    const accentRoot = document.querySelector('.accent-root');
    const accentIndicator = document.querySelector('.accent-indicator');
    const accentThumb = document.querySelector('.accent-thumb');
    expect(accentRoot?.getAttribute('data-tone')).toBe('accent');
    expect(accentIndicator?.getAttribute('data-tone')).toBe('accent');
    expect(accentIndicator?.className).toContain('bg-accent');
    expect(accentIndicator?.className).toContain('rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))');
    expect(accentIndicator?.className).toContain('bg-[image:var(--ae-control-fill-sheen)]');
    expect(accentThumb?.getAttribute('data-tone')).toBe('accent');
    expect(accentThumb?.className).toContain('focus-visible:ring-accent');
    expect(accentThumb?.className).not.toContain('focus-visible:ring-danger');

    const dangerRoot = document.querySelector('.danger-root');
    const dangerIndicator = document.querySelector('.danger-indicator');
    const dangerThumb = document.querySelector('.danger-thumb');
    expect(dangerRoot?.getAttribute('data-tone')).toBe('danger');
    expect(dangerIndicator?.getAttribute('data-tone')).toBe('danger');
    expect(dangerIndicator?.className).toContain('bg-danger');
    expect(dangerIndicator?.className).toContain('rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-alpha))');
    expect(dangerIndicator?.className).toContain('bg-[image:var(--ae-control-fill-sheen)]');
    expect(dangerIndicator?.className).not.toContain('bg-accent');
    expect(dangerThumb?.getAttribute('data-tone')).toBe('danger');
    expect(dangerThumb?.className).toContain('focus-visible:ring-danger');
    expect(dangerThumb?.className).not.toContain('focus-visible:ring-accent');

    const overrideIndicator = document.querySelector('.override-indicator');
    const overrideThumb = document.querySelector('.override-thumb');
    expect(overrideIndicator?.getAttribute('data-tone')).toBe('danger');
    expect(overrideIndicator?.className).toContain('bg-danger');
    expect(overrideThumb?.getAttribute('data-tone')).toBe('accent');
    expect(overrideThumb?.className).toContain('focus-visible:ring-accent');
  });
});
