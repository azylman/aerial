import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Combobox } from './Combobox';

afterEach(cleanup);

interface OptionItem {
  label: string;
  value: string;
  items?: readonly string[];
}

const GROUPED_ITEMS: readonly OptionItem[] = [
  { label: 'Core', value: 'core', items: ['Alpha', 'Beta'] },
];

const SIMPLE_ITEMS = ['Alpha', 'Beta', 'Gamma'];

describe('Combobox', () => {
  it('filters options, inherits size from root, selects items, and clears selection', () => {
    const onValueChange = vi.fn();
    render(
      <Combobox.Root items={SIMPLE_ITEMS} size="sm" onValueChange={onValueChange}>
        <div className="flex items-center gap-1">
          <Combobox.Input
            aria-label="Service"
            placeholder="Pick a service"
            className={(state) => (state.open ? 'input-open' : 'input-closed')}
          />
          <Combobox.Clear className="custom-clear" />
          <Combobox.Trigger
            className={(state) => (state.open ? 'trigger-open' : 'trigger-closed')}
          />
        </div>
        <Combobox.Portal>
          <Combobox.Positioner className="custom-positioner">
            <Combobox.Popup className="custom-popup">
              <Combobox.Status className="custom-status">3 services</Combobox.Status>
              <Combobox.Empty className="custom-empty">No matches</Combobox.Empty>
              <Combobox.List className="custom-list">
                {(item: string) => (
                  <Combobox.Item key={item} value={item} className="custom-item">
                    {item}
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>,
    );

    const input = screen.getByRole('combobox', { name: 'Service' });
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(input.className).toContain('input-closed');

    const trigger = screen.getByRole('button', { name: 'Toggle options' });
    expect(trigger.getAttribute('data-size')).toBe('sm');
    expect(trigger.className).toContain('trigger-closed');

    fireEvent.click(trigger);
    expect(input.className).toContain('input-open');
    expect(trigger.className).toContain('trigger-open');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
    expect(document.querySelector('.custom-popup')).not.toBeNull();
    expect(document.querySelector('.custom-status')?.textContent).toContain('3 services');
    expect(document.querySelector('.custom-list')).not.toBeNull();
    expect(document.querySelector('.custom-empty')).not.toBeNull();

    const betaOption = screen.getByRole('option', { name: 'Beta' });
    expect(betaOption.getAttribute('data-size')).toBe('sm');
    fireEvent.click(betaOption);
    expect(onValueChange).toHaveBeenCalledWith('Beta', expect.anything());

    const clearBtn = screen.getByRole('button', { name: 'Clear selection' });
    expect(clearBtn.className).toContain('custom-clear');
    fireEvent.click(clearBtn);
    expect(onValueChange).toHaveBeenLastCalledWith(null, expect.anything());
  });

  it('supports empty state, groups, collection, value, icon, custom indicator, and render props', () => {
    render(
      <Combobox.Root items={GROUPED_ITEMS} defaultValue="Alpha" open>
        <Combobox.Input aria-label="Grouped" className="custom-input" />
        <Combobox.Value>{(val: string | null) => <span data-testid="val">{val ?? 'none'}</span>}</Combobox.Value>
        <Combobox.Trigger render={<button type="button">Open</button>} className="trigger-render" />
        <Combobox.Clear render={<button type="button">Reset</button>} className="clear-render" />
        <Combobox.Icon className="custom-icon" />
        <Combobox.Icon className="icon-custom-child">
          <span>*</span>
        </Combobox.Icon>
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup>
              <Combobox.List>
                <Combobox.Group items={GROUPED_ITEMS[0]?.items} className="custom-group">
                  <Combobox.GroupLabel className="custom-group-label">Core</Combobox.GroupLabel>
                  <Combobox.Collection>
                    {(item: string) => (
                      <Combobox.Item key={item} value={item} size="sm">
                        {item}
                        <Combobox.ItemIndicator className="custom-indicator" />
                        <Combobox.ItemIndicator className="custom-indicator-child">
                          <span>ok</span>
                        </Combobox.ItemIndicator>
                      </Combobox.Item>
                    )}
                  </Combobox.Collection>
                </Combobox.Group>
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>,
    );

    expect(screen.getByTestId('val').textContent).toBe('Alpha');
    expect(screen.getByRole('combobox', { name: 'Grouped' }).className).toContain('custom-input');
    expect(document.querySelector('.trigger-render')?.textContent).toBe('Open');
    expect(document.querySelector('.clear-render')?.textContent).toBe('Reset');
    expect(document.querySelector('.custom-icon')).not.toBeNull();
    expect(document.querySelector('.icon-custom-child')?.textContent).toBe('*');
    expect(document.querySelector('.custom-group')).not.toBeNull();
    expect(document.querySelector('.custom-group-label')?.textContent).toBe('Core');
    expect(screen.getByRole('option', { name: /Alpha/ }).getAttribute('data-size')).toBe('sm');
    expect(document.querySelector('.custom-indicator')).not.toBeNull();
    expect(document.querySelector('.custom-indicator-child')?.textContent).toBe('ok');
  });

  it('supports keyboard empty filtering and custom trigger/clear children', () => {
    render(
      <Combobox.Root items={SIMPLE_ITEMS} defaultValue="Alpha">
        <Combobox.Input aria-label="Search" />
        <Combobox.Trigger>Menu</Combobox.Trigger>
        <Combobox.Clear>Wipe</Combobox.Clear>
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup className={(state) => (state.open ? 'popup-open' : 'popup-closed')}>
              <Combobox.Empty>No matches</Combobox.Empty>
              <Combobox.List>
                {(item: string) => (
                  <Combobox.Item key={item} value={item}>
                    {item}
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>,
    );

    const input = screen.getByRole('combobox', { name: 'Search' });
    const menuTrigger = screen.getByRole('button', { name: 'Menu' });
    expect(screen.getByRole('button', { name: 'Wipe' })).not.toBeNull();
    fireEvent.click(menuTrigger);
    fireEvent.change(input, { target: { value: 'zzzz' } });
    expect(document.querySelector('.popup-open')).not.toBeNull();
    expect(screen.getByText('No matches')).not.toBeNull();
  });
});
