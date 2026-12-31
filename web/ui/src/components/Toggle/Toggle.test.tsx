import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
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

  it('supports segmented-pill variant on ToggleGroup and propagated Toggle items', () => {
    render(
      <ToggleGroup aria-label="Theme mode" variant="segmented-pill" defaultValue={['dark']}>
        <Toggle value="light">Light</Toggle>
        <Toggle value="dark">Dark</Toggle>
      </ToggleGroup>,
    );

    const group = screen.getByRole('group', { name: 'Theme mode' });
    expect(group.getAttribute('data-variant')).toBe('segmented-pill');
    expect(group.className).toContain('rounded-full');

    const light = screen.getByRole('button', { name: 'Light' });
    const dark = screen.getByRole('button', { name: 'Dark' });
    expect(light.getAttribute('data-variant')).toBe('segmented-pill');
    expect(light.className).toContain('rounded-full');
    expect(dark.getAttribute('data-variant')).toBe('segmented-pill');
    expect(dark.className).toContain('rounded-full');
    expect(dark.getAttribute('aria-pressed')).toBe('true');
  });

  it('supports touch size tier standalone and propagated from ToggleGroup', () => {
    render(
      <>
        <Toggle size="touch">Night mode</Toggle>
        <ToggleGroup aria-label="Touch mode" size="touch" defaultValue={['auto']}>
          <Toggle value="auto">Auto</Toggle>
        </ToggleGroup>
      </>,
    );

    const standalone = screen.getByRole('button', { name: 'Night mode' });
    expect(standalone.getAttribute('data-size')).toBe('touch');
    expect(standalone.className).toContain('h-12');
    expect(standalone.className).toContain('px-4');
    expect(standalone.className).toContain('text-base');
    expect(standalone.className).toContain('touch-manipulation');
    expect(standalone.className).toContain('[-webkit-tap-highlight-color:transparent]');

    const group = screen.getByRole('group', { name: 'Touch mode' });
    expect(group.getAttribute('data-size')).toBe('touch');

    const auto = screen.getByRole('button', { name: 'Auto' });
    expect(auto.getAttribute('data-size')).toBe('touch');
    expect(auto.className).toContain('h-12');
    expect(auto.className).toContain('touch-manipulation');
  });

  it('supports boxed and ghost variants, xs size, and touchTarget propagation', () => {
    render(
      <>
        <ToggleGroup
          aria-label="Chart range"
          variant="boxed"
          size="xs"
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
          variant="boxed"
          size="xs"
          touchTarget
          defaultValue={['top']}
        >
          <Toggle value="top">Top</Toggle>
        </ToggleGroup>
        <Toggle size="xs" touchTarget>
          Standalone
        </Toggle>
        <ToggleGroup
          aria-label="Series filters"
          variant="ghost"
          size="xs"
          multiple
          defaultValue={['cpu']}
        >
          <Toggle value="cpu">CPU</Toggle>
          <Toggle value="mem">Memory</Toggle>
        </ToggleGroup>
      </>,
    );

    const boxedGroup = screen.getByRole('group', { name: 'Chart range' });
    expect(boxedGroup.getAttribute('data-variant')).toBe('boxed');
    expect(boxedGroup.getAttribute('data-size')).toBe('xs');
    expect(boxedGroup.getAttribute('data-touch-target')).toBe('true');
    expect(boxedGroup.className).toContain('rounded-xl');

    const day = screen.getByRole('button', { name: '1D' });
    expect(day.getAttribute('data-variant')).toBe('boxed');
    expect(day.getAttribute('data-size')).toBe('xs');
    expect(day.getAttribute('data-touch-target')).toBe('true');
    expect(day.className).toContain('rounded-lg');
    expect(day.className).toContain('h-6');
    expect(day.className).toContain('px-2');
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

    const standalone = screen.getByRole('button', { name: 'Standalone' });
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

  it('supports media variant using media scrim/ink tokens when unpressed and accent when pressed', () => {
    render(
      <>
        <Toggle variant="media" size="sm">
          Audio
        </Toggle>
        <ToggleGroup aria-label="Camera overlay" variant="media" size="xs" defaultValue={['hd']}>
          <Toggle value="hd">HD</Toggle>
          <Toggle value="sd">SD</Toggle>
        </ToggleGroup>
      </>,
    );

    const audio = screen.getByRole('button', { name: 'Audio' });
    expect(audio.getAttribute('data-variant')).toBe('media');
    expect(audio.className).toContain('--ae-media-scrim-rgb');
    expect(audio.className).toContain('--ae-media-ink-rgb');
    expect(audio.className).toContain('--ae-media-ink');
    expect(audio.className).toContain('data-[pressed]:bg-accent-solid');
    expect(audio.className).toContain('data-[pressed]:text-accent-fg');

    const group = screen.getByRole('group', { name: 'Camera overlay' });
    expect(group.getAttribute('data-variant')).toBe('media');
    expect(group.className).toContain('--ae-media-scrim-rgb');
    expect(group.className).toContain('--ae-media-ink-rgb');

    const hd = screen.getByRole('button', { name: 'HD' });
    expect(hd.getAttribute('data-variant')).toBe('media');
    expect(hd.getAttribute('aria-pressed')).toBe('true');
  });
});
