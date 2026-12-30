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
    expect(input.className).toContain('pointer-coarse:text-base');
    expect(input.className).toContain('input-closed');

    const trigger = screen.getByRole('button', { name: 'Toggle options' });
    expect(trigger.getAttribute('data-size')).toBe('sm');
    expect(trigger.className).toContain('trigger-closed');

    fireEvent.click(trigger);
    expect(input.className).toContain('input-open');
    expect(trigger.className).toContain('trigger-open');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
    expect(document.querySelector('.custom-popup')?.getAttribute('data-prevent-screen-swipe')).toBe(
      'true',
    );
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
                        {item === 'Alpha' ? (
                          <Combobox.ItemIndicator className="custom-indicator" />
                        ) : (
                          <Combobox.ItemIndicator className="custom-indicator-child" keepMounted>
                            <span>ok</span>
                          </Combobox.ItemIndicator>
                        )}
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
    const triggerRender = document.querySelector('.trigger-render');
    expect(triggerRender?.textContent).toBe('Open');
    expect(triggerRender?.className).not.toContain('size-8');
    const clearRender = document.querySelector('.clear-render');
    expect(clearRender?.textContent).toBe('Reset');
    expect(clearRender?.className).not.toContain('size-7');
    expect(document.querySelector('.custom-icon')).not.toBeNull();
    expect(document.querySelector('.icon-custom-child')?.textContent).toBe('*');
    expect(document.querySelector('.custom-group')).not.toBeNull();
    expect(document.querySelector('.custom-group-label')?.textContent).toBe('Core');
    const alphaOption = screen.getByRole('option', { name: /Alpha/ });
    expect(alphaOption.getAttribute('data-size')).toBe('sm');
    expect(alphaOption.querySelectorAll('.custom-indicator').length).toBe(1);
    expect(alphaOption.querySelectorAll('svg').length).toBe(1);
    expect(alphaOption.querySelector('span.truncate')?.querySelector('.custom-indicator')).toBeNull();
    const betaOption = screen.getByRole('option', { name: /Beta/ });
    expect(betaOption.querySelector('.custom-indicator-child')?.textContent).toBe('ok');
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

  it('allows overriding data-prevent-screen-swipe on Combobox.Popup', () => {
    render(
      <Combobox.Root items={SIMPLE_ITEMS} open>
        <Combobox.Input aria-label="Search override" />
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup className="override-popup" data-prevent-screen-swipe="false">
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

    expect(
      document.querySelector('.override-popup')?.getAttribute('data-prevent-screen-swipe'),
    ).toBe('false');
  });

  it('preserves transitions by default and disables them via animated={false} on Root or Popup', () => {
    const { unmount } = render(
      <Combobox.Root items={SIMPLE_ITEMS} open>
        <Combobox.Input aria-label="Default combo" />
        <Combobox.Portal>
          <Combobox.Positioner disableAnchorTracking>
            <Combobox.Popup data-testid="combo-default">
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
    const defaultPopup = screen.getByTestId('combo-default');
    expect(defaultPopup.getAttribute('data-animated')).toBeNull();
    expect(defaultPopup.className).toContain('backdrop-blur-md');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).toContain('duration-150');
    expect(defaultPopup.className).toContain('ease-out');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
    unmount();

    const { unmount: unmountInstant } = render(
      <Combobox.Root items={SIMPLE_ITEMS} open animated={false}>
        <Combobox.Input aria-label="Instant combo" />
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup data-testid="combo-instant">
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
    const instantPopup = screen.getByTestId('combo-instant');
    expect(instantPopup.getAttribute('data-animated')).toBe('false');
    expect(instantPopup.getAttribute('data-prevent-screen-swipe')).toBe('true');
    expect(instantPopup.classList.contains('transition-none')).toBe(true);
    expect(instantPopup.className).not.toContain('transition-[');
    expect(instantPopup.className).not.toContain('duration-');
    expect(instantPopup.className).not.toContain('ease-');
    expect(instantPopup.className).not.toContain('data-[starting-style]:');
    expect(instantPopup.className).not.toContain('data-[ending-style]:');
    unmountInstant();

    render(
      <Combobox.Root items={SIMPLE_ITEMS} open>
        <Combobox.Input aria-label="Override combo" />
        <Combobox.Portal>
          <Combobox.Positioner>
            <Combobox.Popup animated={false} data-testid="combo-override">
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
    const overridePopup = screen.getByTestId('combo-override');
    expect(overridePopup.getAttribute('data-animated')).toBe('false');
    expect(overridePopup.classList.contains('transition-none')).toBe(true);
    expect(overridePopup.className).not.toContain('transition-[');
  });
});
