import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Toggle, ToggleGroup } from './Toggle';

afterEach(cleanup);

describe('Toggle', () => {
  it('renders standalone segmented toggle with md default size and string className', () => {
    render(<Toggle className="custom-toggle">Mute</Toggle>);
    const button = screen.getByRole('button', { name: 'Mute' });
    expect(button.getAttribute('data-variant')).toBe('segmented');
    expect(button.getAttribute('data-size')).toBe('md');
    expect(button.getAttribute('aria-pressed')).toBe('false');
    expect(button.className).toContain('custom-toggle');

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
        <Toggle value="list" size="sm" variant="ghost">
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
    expect(list.getAttribute('data-variant')).toBe('ghost');
    expect(list.getAttribute('data-size')).toBe('sm');
    expect(list.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(list);
    expect(list.getAttribute('aria-pressed')).toBe('true');
    expect(grid.getAttribute('aria-pressed')).toBe('false');
  });

  it('supports multiple selection, segmented variant, and state-callback className', () => {
    render(
      <ToggleGroup
        aria-label="Filters"
        variant="segmented"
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
    expect(group.getAttribute('data-variant')).toBe('segmented');
    expect(group.getAttribute('data-size')).toBe('sm');
    expect(group.className).toContain('group-multi');

    const errors = screen.getByRole('button', { name: 'Errors' });
    const warnings = screen.getByRole('button', { name: 'Warnings' });
    fireEvent.click(warnings);
    expect(errors.getAttribute('aria-pressed')).toBe('true');
    expect(warnings.getAttribute('aria-pressed')).toBe('true');
  });

  it('supports touchTarget standalone and propagated from ToggleGroup', () => {
    render(
      <>
        <Toggle size="md" touchTarget>
          Night mode
        </Toggle>
        <ToggleGroup
          aria-label="Chart range"
          variant="segmented"
          size="sm"
          touchTarget
          defaultValue={['day']}
        >
          <Toggle value="day">1D</Toggle>
          <Toggle value="week" touchTarget={false}>
            1W
          </Toggle>
        </ToggleGroup>
        <ToggleGroup
          aria-label="Vertical actions"
          orientation="vertical"
          variant="segmented"
          size="sm"
          touchTarget
          defaultValue={['top']}
        >
          <Toggle value="top">Top</Toggle>
        </ToggleGroup>
        <ToggleGroup
          aria-label="Series filters"
          variant="ghost"
          size="sm"
          multiple
          defaultValue={['cpu']}
        >
          <Toggle value="cpu">CPU</Toggle>
          <Toggle value="mem">Memory</Toggle>
        </ToggleGroup>
      </>,
    );

    const segmentedGroup = screen.getByRole('group', { name: 'Chart range' });
    expect(segmentedGroup.getAttribute('data-variant')).toBe('segmented');
    expect(segmentedGroup.getAttribute('data-size')).toBe('sm');
    expect(segmentedGroup.getAttribute('data-touch-target')).toBe('true');
    expect(segmentedGroup.className).toContain('rounded-full');

    const day = screen.getByRole('button', { name: '1D' });
    expect(day.getAttribute('data-variant')).toBe('segmented');
    expect(day.getAttribute('data-size')).toBe('sm');
    expect(day.getAttribute('data-touch-target')).toBe('true');
    expect(day.className).toContain('rounded-full');
    expect(day.className).toContain('h-7');
    expect(day.className).toContain('px-2.5');
    expect(day.className).toContain('after:min-h-12');
    expect(day.className).toContain('after:inset-x-0');
    expect(day.className).not.toContain('after:min-w-12');

    const week = screen.getByRole('button', { name: '1W' });
    expect(week.getAttribute('data-touch-target')).toBeNull();
    expect(week.className).not.toContain('after:min-h-12');

    const top = screen.getByRole('button', { name: 'Top' });
    expect(top.className).toContain('after:min-w-12');
    expect(top.className).toContain('after:inset-y-0');
    expect(top.className).not.toContain('after:min-h-12');

    const standalone = screen.getByRole('button', { name: 'Night mode' });
    expect(standalone.getAttribute('data-touch-target')).toBe('true');
    expect(standalone.className).toContain('after:min-h-12');
    expect(standalone.className).toContain('after:min-w-12');

    const ghostGroup = screen.getByRole('group', { name: 'Series filters' });
    expect(ghostGroup.getAttribute('data-variant')).toBe('ghost');
    expect(ghostGroup.getAttribute('data-touch-target')).toBeNull();

    const cpu = screen.getByRole('button', { name: 'CPU' });
    expect(cpu.getAttribute('data-variant')).toBe('ghost');
    expect(cpu.className).toContain('opacity-50');
    expect(cpu.className).toContain('data-[pressed]:opacity-100');
    expect(cpu.className).toContain('data-[pressed]:data-[disabled]:opacity-50');
  });
});
