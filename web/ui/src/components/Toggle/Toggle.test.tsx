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
    expect(button.className).toContain('h-9');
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
    expect(button.className).toContain('h-8');
    expect(button.className).toContain('is-pressed');

    fireEvent.click(button);
    expect(button.className).toContain('is-idle');
  });

  it('supports flat tile variant for multi-line selectable cards', () => {
    render(
      <Toggle variant="tile" touchTarget>
        Google Workspace
      </Toggle>,
    );
    const button = screen.getByRole('button', { name: 'Google Workspace' });
    expect(button.getAttribute('data-variant')).toBe('tile');
    expect(button.className).toContain('rounded-md');
    expect(button.className).not.toContain('rounded-full');
    expect(button.className).toContain('whitespace-normal');
    expect(button.className).toContain('p-3.5');
    expect(button.className).toContain('data-[pressed]:border-accent');
    expect(button.className).toContain('data-[pressed]:bg-accent-soft');
    expect(button.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(button);
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect(button.hasAttribute('data-pressed')).toBe(true);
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
        <Toggle value="list" size="sm" variant="media">
          List
        </Toggle>
      </ToggleGroup>,
    );

    const group = screen.getByRole('group', { name: 'View mode' });
    expect(group.getAttribute('data-variant')).toBe('segmented');
    expect(group.getAttribute('data-size')).toBe('md');
    expect(group.className).toContain('h-9');
    expect(group.className).toContain('data-[orientation=vertical]:h-auto');
    expect(group.className).toContain('custom-group');

    const grid = screen.getByRole('button', { name: 'Grid' });
    const list = screen.getByRole('button', { name: 'List' });
    expect(grid.getAttribute('data-variant')).toBe('segmented');
    expect(grid.getAttribute('data-size')).toBe('md');
    expect(grid.className).toContain('h-full');
    expect(grid.className).toContain('px-3');
    expect(grid.className).toContain('text-sm');
    expect(grid.getAttribute('aria-pressed')).toBe('true');
    expect(list.getAttribute('data-variant')).toBe('media');
    expect(list.getAttribute('data-size')).toBe('sm');
    expect(list.className).toContain('h-full');
    expect(list.className).toContain('px-2.5');
    expect(list.className).toContain('text-xs');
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
          aria-label="Stream controls"
          variant="media"
          size="sm"
          multiple
          defaultValue={['audio']}
        >
          <Toggle value="audio">Audio</Toggle>
          <Toggle value="live">Live</Toggle>
        </ToggleGroup>
      </>,
    );

    const segmentedGroup = screen.getByRole('group', { name: 'Chart range' });
    expect(segmentedGroup.getAttribute('data-variant')).toBe('segmented');
    expect(segmentedGroup.getAttribute('data-size')).toBe('sm');
    expect(segmentedGroup.getAttribute('data-touch-target')).toBe('true');
    expect(segmentedGroup.className).toContain('rounded-full');
    expect(segmentedGroup.className).toContain('h-8');

    const day = screen.getByRole('button', { name: '1D' });
    expect(day.getAttribute('data-variant')).toBe('segmented');
    expect(day.getAttribute('data-size')).toBe('sm');
    expect(day.getAttribute('data-touch-target')).toBe('true');
    expect(day.className).toContain('rounded-full');
    expect(day.className).toContain('h-full');
    expect(day.className).toContain('px-2.5');
    expect(day.className).toContain('after:min-h-12');
    expect(day.className).toContain('after:inset-x-0');
    expect(day.className).not.toContain('after:min-w-12');

    const week = screen.getByRole('button', { name: '1W' });
    expect(week.getAttribute('data-touch-target')).toBeNull();
    expect(week.className).not.toContain('after:min-h-12');

    const top = screen.getByRole('button', { name: 'Top' });
    expect(top.className).toContain('h-8');
    expect(top.className).toContain('min-h-11');
    expect(top.className).toContain('after:min-w-12');
    expect(top.className).toContain('after:inset-y-0');
    expect(top.className).not.toContain('after:min-h-12');

    const standalone = screen.getByRole('button', { name: 'Night mode' });
    expect(standalone.getAttribute('data-touch-target')).toBe('true');
    expect(standalone.className).toContain('after:min-h-12');
    expect(standalone.className).toContain('after:min-w-12');

    const mediaGroup = screen.getByRole('group', { name: 'Stream controls' });
    expect(mediaGroup.getAttribute('data-variant')).toBe('media');
    expect(mediaGroup.getAttribute('data-touch-target')).toBeNull();

    const audio = screen.getByRole('button', { name: 'Audio' });
    expect(audio.getAttribute('data-variant')).toBe('media');
    expect(audio.className).toContain('rounded-full');
    expect(audio.className).toContain('data-[pressed]:bg-accent-solid');
  });

  it('supports scrollable horizontal ToggleGroup and vertical guard', () => {
    render(
      <>
        <ToggleGroup
          aria-label="Scrollable touch filters"
          variant="segmented"
          size="sm"
          touchTarget
          scrollable
          defaultValue={['all']}
        >
          <Toggle value="all">All</Toggle>
          <Toggle value="alerts" touchTarget={false}>
            Alerts
          </Toggle>
        </ToggleGroup>
        <ToggleGroup
          aria-label="Scrollable vertical actions"
          orientation="vertical"
          variant="segmented"
          size="sm"
          touchTarget
          scrollable
          defaultValue={['item']}
        >
          <Toggle value="item">Item</Toggle>
        </ToggleGroup>
      </>,
    );

    const touchGroup = screen.getByRole('group', { name: 'Scrollable touch filters' });
    expect(touchGroup.getAttribute('data-scrollable')).toBe('true');
    expect(touchGroup.className).toContain('ae-scrollbar-none');
    expect(touchGroup.className).not.toContain('h-8');

    const all = screen.getByRole('button', { name: 'All' });
    expect(all.getAttribute('data-touch-target')).toBe('true');
    expect(all.className).toContain('min-h-11');
    expect(all.className).toContain('touch-manipulation');
    expect(all.className).not.toContain('after:min-h-12');
    expect(all.className).not.toContain('after:min-w-12');

    const alerts = screen.getByRole('button', { name: 'Alerts' });
    expect(alerts.getAttribute('data-touch-target')).toBeNull();
    expect(alerts.className).not.toContain('min-h-11');
    expect(alerts.className).not.toContain('after:min-h-12');

    const verticalGroup = screen.getByRole('group', { name: 'Scrollable vertical actions' });
    expect(verticalGroup.getAttribute('data-scrollable')).toBeNull();
    expect(verticalGroup.className).not.toContain('overflow-x-auto');
    expect(verticalGroup.className).not.toContain('ae-scrollbar-none');

    const item = screen.getByRole('button', { name: 'Item' });
    expect(item.className).toContain('min-h-11');
    expect(item.className).toContain('after:min-w-12');
  });

  it('keeps intrinsic item height when wrap is enabled on a horizontal ToggleGroup', () => {
    render(
      <ToggleGroup aria-label="Wrapped pills" size="sm" wrap defaultValue={['all']}>
        <Toggle value="all">All</Toggle>
        <Toggle value="open">Open</Toggle>
      </ToggleGroup>,
    );

    const group = screen.getByRole('group', { name: 'Wrapped pills' });
    expect(group.getAttribute('data-wrap')).toBe('true');
    expect(group.className).toContain('flex-wrap');
    expect(group.className).not.toContain('h-8');

    const all = screen.getByRole('button', { name: 'All' });
    expect(all.className).toContain('h-8');
    expect(all.className).not.toContain('h-full');
  });
});
