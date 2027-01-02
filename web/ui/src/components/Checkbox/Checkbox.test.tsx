import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Checkbox, CheckboxGroup } from './Checkbox';

afterEach(cleanup);

describe('Checkbox', () => {
  it('toggles checked state and renders checkmark and indeterminate SVG indicators', () => {
    const onCheckedChange = vi.fn();
    const { rerender } = render(
      <label className="flex items-center gap-2">
        <Checkbox.Root
          checked={false}
          onCheckedChange={onCheckedChange}
          className="custom-checkbox"
        >
          <Checkbox.Indicator className="custom-indicator" />
        </Checkbox.Root>
        <span>Enable alerts</span>
      </label>,
    );

    const checkbox = screen.getByRole('checkbox', { name: 'Enable alerts' });
    expect(checkbox.getAttribute('aria-checked')).toBe('false');
    expect(checkbox.getAttribute('data-size')).toBe('md');
    expect(checkbox.className).toContain('custom-checkbox');
    expect(checkbox.className).not.toContain('duration-150');
    expect(checkbox.className).toContain('motion-reduce:transition-none');
    expect(checkbox.className).toContain('[[data-motion=reduced]_&]:transition-none');

    fireEvent.click(checkbox);
    expect(onCheckedChange).toHaveBeenCalledWith(true, expect.anything());

    rerender(
      <label className="flex items-center gap-2">
        <Checkbox.Root checked onCheckedChange={onCheckedChange}>
          <Checkbox.Indicator className="custom-indicator" />
        </Checkbox.Root>
        <span>Enable alerts</span>
      </label>,
    );
    const checkedSvg = checkbox.querySelector('.custom-indicator svg');
    expect(checkedSvg?.getAttribute('data-name')).toBe('check');

    rerender(
      <label className="flex items-center gap-2">
        <Checkbox.Root checked={false} indeterminate onCheckedChange={onCheckedChange}>
          <Checkbox.Indicator className="custom-indicator" />
        </Checkbox.Root>
        <span>Enable alerts</span>
      </label>,
    );
    expect(checkbox.getAttribute('aria-checked')).toBe('mixed');
    const indSvg = checkbox.querySelector('.custom-indicator svg');
    expect(indSvg?.getAttribute('data-name')).toBe('minus');
  });

  it('supports CheckboxGroup size inheritance, touchTarget, per-item override, and callback classNames', () => {
    const onValueChange = vi.fn();
    render(
      <CheckboxGroup
        aria-label="Channels"
        size="md"
        touchTarget
        defaultValue={['email']}
        onValueChange={onValueChange}
        className={(s) => (s.disabled ? 'g-disabled' : 'g-enabled')}
      >
        <label className="flex items-center gap-2">
          <Checkbox.Root
            value="email"
            className={(s) => (s.checked ? 'c-checked' : 'c-unchecked')}
          >
            <Checkbox.Indicator className={(s) => (s.checked ? 'i-checked' : 'i-unchecked')} />
          </Checkbox.Root>
          <span>Email</span>
        </label>
        <label className="flex items-center gap-2">
          <Checkbox.Root value="sms" size="sm">
            <Checkbox.Indicator>
              <span data-testid="custom-check">ok</span>
            </Checkbox.Indicator>
          </Checkbox.Root>
          <span>SMS</span>
        </label>
      </CheckboxGroup>,
    );

    const group = screen.getByRole('group', { name: 'Channels' });
    expect(group.getAttribute('data-size')).toBe('md');
    expect(group.getAttribute('data-touch-target')).toBe('true');
    expect(group.className).toContain('g-enabled');
    expect(group.className).toContain('flex-col');

    const email = screen.getByRole('checkbox', { name: 'Email' });
    const sms = screen.getByRole('checkbox', { name: 'SMS' });
    expect(email.getAttribute('data-size')).toBe('md');
    expect(email.getAttribute('data-touch-target')).toBe('true');
    expect(email.className).toContain('c-checked');
    expect(email.className).toContain('data-[checked]:bg-accent-solid');
    const emailIndicator = email.querySelector('.i-checked');
    expect(emailIndicator?.className).toContain('inline-flex');
    expect(emailIndicator?.className).not.toContain('duration-150');
    expect(emailIndicator?.className).toContain('motion-reduce:transition-none');
    expect(emailIndicator?.className).toContain('[[data-motion=reduced]_&]:transition-none');
    const emailIcon = emailIndicator?.querySelector('svg');
    expect(emailIcon?.getAttribute('data-name')).toBe('check');
    expect(emailIcon?.getAttribute('width')).toBe('14');
    expect(emailIcon?.getAttribute('height')).toBe('14');
    expect(sms.getAttribute('data-size')).toBe('sm');

    fireEvent.click(sms);
    expect(onValueChange).toHaveBeenCalledWith(['email', 'sms'], expect.anything());
    expect(screen.getByTestId('custom-check').textContent).toBe('ok');
  });
});
