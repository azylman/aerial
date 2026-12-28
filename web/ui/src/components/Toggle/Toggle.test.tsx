import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Toggle, ToggleGroup } from './Toggle';

afterEach(cleanup);

describe('Toggle', () => {
  it('renders standalone pill toggle with md default size and string className', () => {
    render(<Toggle className="custom-toggle">Mute</Toggle>);
    const button = screen.getByRole('button', { name: 'Mute' });
    expect(button.getAttribute('data-variant')).toBe('pill');
    expect(button.getAttribute('data-size')).toBe('md');
    expect(button.getAttribute('aria-pressed')).toBe('false');
    expect(button.className).toContain('custom-toggle');
    expect(button.className).toContain('motion-reduce:transition-none');

    fireEvent.click(button);
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect(button.hasAttribute('data-pressed')).toBe(true);
  });

  it('supports segmented variant, sm size, and state-callback className', () => {
    render(
      <Toggle
        variant="segmented"
        size="sm"
        defaultPressed
        className={(state) => (state.pressed ? 'is-pressed' : 'is-idle')}
      >
        Compact
      </Toggle>,
    );
    const button = screen.getByRole('button', { name: 'Compact' });
    expect(button.getAttribute('data-variant')).toBe('segmented');
    expect(button.getAttribute('data-size')).toBe('sm');
    expect(button.className).toContain('is-pressed');

    fireEvent.click(button);
    expect(button.className).toContain('is-idle');
  });

  it('ignores clicks when disabled', () => {
    const onPressedChange = vi.fn();
    render(
      <Toggle disabled onPressedChange={onPressedChange}>
        Locked
      </Toggle>,
    );
    const button = screen.getByRole('button', { name: 'Locked' });
    expect(button.hasAttribute('data-disabled')).toBe(true);
    fireEvent.click(button);
    expect(onPressedChange).not.toHaveBeenCalled();
  });
});

describe('ToggleGroup', () => {
  it('propagates variant and size to children and supports overrides', () => {
    render(
      <ToggleGroup
        aria-label="View mode"
        defaultValue={['grid']}
        className="custom-group"
      >
        <Toggle value="grid">Grid</Toggle>
        <Toggle value="list" size="sm" variant="pill">
          List
        </Toggle>
      </ToggleGroup>,
    );

    const group = screen.getByRole('group', { name: 'View mode' });
    expect(group.getAttribute('data-variant')).toBe('segmented');
    expect(group.getAttribute('data-size')).toBe('md');
    expect(group.className).toContain('custom-group');

    const grid = screen.getByRole('button', { name: 'Grid' });
    const list = screen.getByRole('button', { name: 'List' });
    expect(grid.getAttribute('data-variant')).toBe('segmented');
    expect(grid.getAttribute('data-size')).toBe('md');
    expect(grid.getAttribute('aria-pressed')).toBe('true');
    expect(list.getAttribute('data-variant')).toBe('pill');
    expect(list.getAttribute('data-size')).toBe('sm');
    expect(list.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(list);
    expect(list.getAttribute('aria-pressed')).toBe('true');
    expect(grid.getAttribute('aria-pressed')).toBe('false');
  });

  it('supports multiple selection, pill variant, and state-callback className', () => {
    render(
      <ToggleGroup
        aria-label="Filters"
        variant="pill"
        size="sm"
        multiple
        defaultValue={['errors']}
        className={(state) => (state.multiple ? 'group-multi' : 'group-single')}
      >
        <Toggle value="errors">Errors</Toggle>
        <Toggle value="warnings">Warnings</Toggle>
      </ToggleGroup>,
    );

    const group = screen.getByRole('group', { name: 'Filters' });
    expect(group.getAttribute('data-variant')).toBe('pill');
    expect(group.getAttribute('data-size')).toBe('sm');
    expect(group.className).toContain('group-multi');

    const errors = screen.getByRole('button', { name: 'Errors' });
    const warnings = screen.getByRole('button', { name: 'Warnings' });
    fireEvent.click(warnings);
    expect(errors.getAttribute('aria-pressed')).toBe('true');
    expect(warnings.getAttribute('aria-pressed')).toBe('true');
  });

  it('disables group items and ignores clicks when disabled', () => {
    const onValueChange = vi.fn();
    render(
      <ToggleGroup aria-label="Locked group" disabled onValueChange={onValueChange}>
        <Toggle value="a">Alpha</Toggle>
        <Toggle value="b">Beta</Toggle>
      </ToggleGroup>,
    );

    const alpha = screen.getByRole('button', { name: 'Alpha' });
    expect(alpha.hasAttribute('data-disabled')).toBe(true);
    fireEvent.click(alpha);
    expect(onValueChange).not.toHaveBeenCalled();
  });
});
