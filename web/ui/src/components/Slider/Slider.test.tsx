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
});
