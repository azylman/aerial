import { cleanup, render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { AlertDialog } from '../components/AlertDialog/AlertDialog';
import { Combobox } from '../components/Combobox/Combobox';
import { Dialog } from '../components/Dialog/Dialog';
import { Drawer } from '../components/Drawer/Drawer';
import { Select } from '../components/Select/Select';
import { Tooltip } from '../components/Tooltip/Tooltip';
import { PortalContainerProvider } from './PortalContainer';

afterEach(cleanup);

function withHosts(fn: (contextHost: HTMLDivElement, overrideHost: HTMLDivElement) => void) {
  const contextHost = document.createElement('div');
  contextHost.setAttribute('data-theme', 'light');
  const overrideHost = document.createElement('div');
  overrideHost.setAttribute('data-theme', 'dark');
  document.body.append(contextHost, overrideHost);
  try {
    fn(contextHost, overrideHost);
  } finally {
    contextHost.remove();
    overrideHost.remove();
  }
}

describe('PortalContainerProvider', () => {
  const cases: Array<{ name: string; element: ReactNode; findNode: () => HTMLElement }> = [
    {
      name: 'Dialog.Portal',
      element: (
        <Dialog.Root open>
          <Dialog.Portal>
            <Dialog.Popup>Context dialog</Dialog.Popup>
          </Dialog.Portal>
        </Dialog.Root>
      ),
      findNode: () => screen.getByText('Context dialog'),
    },
    {
      name: 'AlertDialog.Portal',
      element: (
        <AlertDialog.Root open>
          <AlertDialog.Portal>
            <AlertDialog.Popup>Context alert</AlertDialog.Popup>
          </AlertDialog.Portal>
        </AlertDialog.Root>
      ),
      findNode: () => screen.getByText('Context alert'),
    },
    {
      name: 'Drawer.Portal',
      element: (
        <Drawer.Root open>
          <Drawer.Portal>
            <Drawer.Popup>Context drawer</Drawer.Popup>
          </Drawer.Portal>
        </Drawer.Root>
      ),
      findNode: () => screen.getByText('Context drawer'),
    },
    {
      name: 'Select.Portal',
      element: (
        <Select.Root open items={{ a: 'Alpha' }} defaultValue="a">
          <Select.Trigger aria-label="Select item">
            <Select.Value />
          </Select.Trigger>
          <Select.Portal>
            <Select.Positioner>
              <Select.Popup>
                <Select.Item value="a">Alpha</Select.Item>
              </Select.Popup>
            </Select.Positioner>
          </Select.Portal>
        </Select.Root>
      ),
      findNode: () => screen.getByRole('option', { name: 'Alpha' }),
    },
    {
      name: 'Combobox.Portal',
      element: (
        <Combobox.Root open items={['one']}>
          <Combobox.Input aria-label="Combo item" />
          <Combobox.Portal>
            <Combobox.Positioner>
              <Combobox.Popup>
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
        </Combobox.Root>
      ),
      findNode: () => screen.getByRole('option', { name: 'one' }),
    },
    {
      name: 'Tooltip.Portal',
      element: (
        <Tooltip.Provider>
          <Tooltip.Root open>
            <Tooltip.Trigger>Hover</Tooltip.Trigger>
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup>Context tooltip</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
        </Tooltip.Provider>
      ),
      findNode: () => screen.getByText('Context tooltip'),
    },
  ];

  it.each(cases)('routes $name into the context container', ({ element, findNode }) => {
    withHosts((contextHost) => {
      render(<PortalContainerProvider container={contextHost}>{element}</PortalContainerProvider>);
      const node = findNode();
      expect(contextHost.contains(node)).toBe(true);
    });
  });

  it('respects an explicit container prop over the context container', () => {
    withHosts((contextHost, overrideHost) => {
      render(
        <PortalContainerProvider container={contextHost}>
          <Dialog.Root open>
            <Dialog.Portal container={overrideHost}>
              <Dialog.Popup>Override dialog</Dialog.Popup>
            </Dialog.Portal>
          </Dialog.Root>
        </PortalContainerProvider>,
      );

      const node = screen.getByText('Override dialog');
      expect(overrideHost.contains(node)).toBe(true);
      expect(contextHost.contains(node)).toBe(false);
    });
  });

  it('falls back to document.body when no provider is present', () => {
    render(
      <Dialog.Root open>
        <Dialog.Portal>
          <Dialog.Popup>Default portal dialog</Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>,
    );

    const node = screen.getByText('Default portal dialog');
    expect(document.body.contains(node)).toBe(true);
  });
});
