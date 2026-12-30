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
});
