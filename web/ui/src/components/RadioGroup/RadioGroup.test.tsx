import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Radio, RadioGroup } from './RadioGroup';

afterEach(cleanup);

describe('RadioGroup', () => {
  it('supports inline radio rows with arrow-key selection and roving tabindex', () => {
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
    expect(group.getAttribute('data-variant')).toBe('inline');
    expect(group.className).toContain('custom-group');

    const canary = screen.getByRole('radio', { name: 'Canary' });
    const rolling = screen.getByRole('radio', { name: 'Rolling' });
    expect(canary.getAttribute('aria-checked')).toBe('true');
    expect(canary.getAttribute('data-variant')).toBe('inline');
    expect(canary.className).toContain('custom-radio');
    expect(canary.querySelector('.custom-indicator')).not.toBeNull();
    expect(rolling.getAttribute('aria-checked')).toBe('false');

    expect(canary.getAttribute('tabindex')).toBe('0');
    expect(rolling.getAttribute('tabindex')).toBe('-1');

    canary.focus();
    fireEvent.keyDown(canary, { key: 'ArrowDown' });
    fireEvent.focus(rolling);
    fireEvent.keyUp(rolling, { key: ' ' });
    expect(onValueChange).toHaveBeenCalledWith('rolling', expect.anything());
    expect(rolling.getAttribute('aria-checked')).toBe('true');
    expect(canary.getAttribute('aria-checked')).toBe('false');
  });

  it('supports card variant, custom indicator content, overrides, and callback classNames', () => {
    render(
      <RadioGroup
        aria-label="Plan"
        variant="card"
        defaultValue="pro"
        className={(state) => (state.disabled ? 'group-disabled' : 'group-enabled')}
      >
        <Radio.Root
          value="starter"
          className={(state) => (state.checked ? 'card-checked' : 'card-unchecked')}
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
        <Radio.Root value="custom" variant="inline">
          <Radio.Indicator />
        </Radio.Root>
      </RadioGroup>,
    );

    const group = screen.getByRole('radiogroup', { name: 'Plan' });
    expect(group.getAttribute('data-variant')).toBe('card');
    expect(group.className).toContain('group-enabled');

    const starter = screen.getByRole('radio', { name: /Starter/ });
    const pro = screen.getByRole('radio', { name: /Pro/ });
    const inlineOverride = screen.getAllByRole('radio')[2];
    expect(starter.className).toContain('card-unchecked');
    expect(pro.getAttribute('data-variant')).toBe('card');
    expect(pro.querySelector('.custom-badge')?.textContent).toBe('Active');
    expect(inlineOverride?.getAttribute('data-variant')).toBe('inline');

    fireEvent.click(starter);
    expect(starter.className).toContain('card-checked');
    expect(starter.querySelector('.ind-checked')?.textContent).toBe('Selected');
  });
});
