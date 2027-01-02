import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Radio, RadioGroup } from './RadioGroup';

afterEach(cleanup);

describe('RadioGroup', () => {
  it('supports inline radio rows and updates checked state on selection', () => {
    const onValueChange = vi.fn();
    render(
      <RadioGroup
        aria-label="Rollout mode"
        defaultValue="canary"
        onValueChange={onValueChange}
        className="custom-group"
      >
        <label className="flex items-center gap-2">
          <Radio.Root value="canary" className="custom-radio">
            <Radio.Indicator className="custom-indicator" />
          </Radio.Root>
          <span>Canary</span>
        </label>
        <label className="flex items-center gap-2">
          <Radio.Root value="rolling">
            <Radio.Indicator />
          </Radio.Root>
          <span>Rolling</span>
        </label>
      </RadioGroup>,
    );

    const group = screen.getByRole('radiogroup', { name: 'Rollout mode' });
    expect(group.className).toContain('custom-group');

    const canary = screen.getByRole('radio', { name: 'Canary' });
    const rolling = screen.getByRole('radio', { name: 'Rolling' });
    expect(canary.getAttribute('aria-checked')).toBe('true');
    expect(canary.className).toContain('custom-radio');
    expect(canary.querySelector('.custom-indicator')).not.toBeNull();
    expect(rolling.getAttribute('aria-checked')).toBe('false');

    fireEvent.click(rolling);
    expect(onValueChange).toHaveBeenCalledWith('rolling', expect.anything());
    expect(rolling.getAttribute('aria-checked')).toBe('true');
    expect(canary.getAttribute('aria-checked')).toBe('false');
  });

  it('supports custom indicator content and callback classNames', () => {
    render(
      <RadioGroup
        aria-label="Plan"
        defaultValue="pro"
        className={(state) => (state.disabled ? 'group-disabled' : 'group-enabled')}
      >
        <Radio.Root
          value="starter"
          className={(state) => (state.checked ? 'radio-checked' : 'radio-unchecked')}
        >
          <span>Starter</span>
          <Radio.Indicator
            className={(state) => (state.checked ? 'ind-checked' : 'ind-unchecked')}
          >
            <span>Selected</span>
          </Radio.Indicator>
        </Radio.Root>
        <Radio.Root value="pro">
          <span>Pro</span>
          <Radio.Indicator className="custom-badge">
            <span>Active</span>
          </Radio.Indicator>
        </Radio.Root>
      </RadioGroup>,
    );

    const group = screen.getByRole('radiogroup', { name: 'Plan' });
    expect(group.className).toContain('group-enabled');

    const starter = screen.getByRole('radio', { name: /Starter/ });
    const pro = screen.getByRole('radio', { name: /Pro/ });
    expect(starter.className).toContain('radio-unchecked');
    expect(pro.querySelector('.custom-badge')?.textContent).toBe('Active');

    fireEvent.click(starter);
    expect(starter.className).toContain('radio-checked');
    expect(starter.querySelector('.ind-checked')?.textContent).toBe('Selected');
  });

  it('omits default circular dot classes when given a custom render element', () => {
    render(
      <RadioGroup aria-label="Layout" defaultValue="grid">
        <Radio.Root value="grid" className="custom-card" render={<div />}>
          <span>Grid view</span>
          <Radio.Indicator />
        </Radio.Root>
        <Radio.Root value="list" className="custom-card" render={<div />}>
          <span>List view</span>
          <Radio.Indicator />
        </Radio.Root>
      </RadioGroup>,
    );

    const grid = screen.getByRole('radio', { name: 'Grid view' });
    const list = screen.getByRole('radio', { name: 'List view' });
    expect(grid.className).toContain('custom-card');
    expect(grid.className).not.toContain('size-4.5');
    expect(grid.className).not.toContain('rounded-full');

    fireEvent.click(screen.getByText('List view'));
    expect(list.getAttribute('aria-checked')).toBe('true');
    expect(grid.getAttribute('aria-checked')).toBe('false');
  });

  it('supports touchTarget propagation, coarse-pointer hit area, and reduced-motion guards', () => {
    render(
      <RadioGroup aria-label="Touch rollout" defaultValue="a" touchTarget>
        <Radio.Root value="a" aria-label="Option A">
          <Radio.Indicator />
        </Radio.Root>
      </RadioGroup>,
    );

    const group = screen.getByRole('radiogroup', { name: 'Touch rollout' });
    const radio = screen.getByRole('radio', { name: 'Option A' });
    expect(group.getAttribute('data-touch-target')).toBe('true');
    expect(radio.getAttribute('data-touch-target')).toBe('true');
    expect(radio.className).toContain('after:min-h-12');
    expect(radio.className).not.toContain('pointer-coarse:after:min-h-11');
    expect(radio.className).toContain('[[data-motion=reduced]_&]:transition-none');
  });
});
