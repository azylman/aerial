import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Drawer } from './Drawer';

afterEach(cleanup);

describe('Drawer', () => {
  it('opens with default right side and md size, renders body, and closes with icon button', () => {
    render(
      <Drawer.Root>
        <Drawer.Trigger>Open drawer</Drawer.Trigger>
        <Drawer.Portal>
          <Drawer.Backdrop className="custom-backdrop" />
          <Drawer.Popup className={(state) => (state.open ? 'drawer-open' : 'drawer-closed')}>
            <Drawer.Header className="custom-header">
              <Drawer.Title className="custom-title">Diagnostics</Drawer.Title>
              <Drawer.Close />
            </Drawer.Header>
            <Drawer.Body className="custom-body">Service healthy</Drawer.Body>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open drawer' }));

    const popup = screen.getByRole('dialog', { name: 'Diagnostics' });
    expect(popup.getAttribute('data-side')).toBe('right');
    expect(popup.getAttribute('data-size')).toBe('md');
    expect(popup.className).toContain('drawer-open');
    expect(popup.querySelector('.custom-header')).not.toBeNull();
    expect(screen.getByText('Service healthy').className).toContain('custom-body');
    expect(document.querySelector('.custom-backdrop')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Close drawer' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('supports controlled open/onOpenChange, keepMounted, side variants, and custom close label', () => {
    const onOpenChange = vi.fn();
    const { rerender } = render(
      <Drawer.Root open={false} onOpenChange={onOpenChange}>
        <Drawer.Portal keepMounted>
          <Drawer.Backdrop />
          <Drawer.Popup side="bottom" size="sm" data-testid="sheet">
            <Drawer.Title>Mobile Sheet</Drawer.Title>
            <Drawer.Body>Kept mounted body</Drawer.Body>
            <Drawer.Close>Done</Drawer.Close>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const closedPopup = screen.getByTestId('sheet');
    expect(closedPopup.getAttribute('data-side')).toBe('bottom');
    expect(closedPopup.getAttribute('data-size')).toBe('sm');
    expect(closedPopup.hasAttribute('data-closed')).toBe(true);

    rerender(
      <Drawer.Root open onOpenChange={onOpenChange}>
        <Drawer.Portal keepMounted>
          <Drawer.Backdrop />
          <Drawer.Popup side="left" size="sm" data-testid="sheet">
            <Drawer.Title>Mobile Sheet</Drawer.Title>
            <Drawer.Body>Kept mounted body</Drawer.Body>
            <Drawer.Close>Done</Drawer.Close>
          </Drawer.Popup>
        </Drawer.Portal>
      </Drawer.Root>,
    );

    const openPopup = screen.getByRole('dialog', { name: 'Mobile Sheet' });
    expect(openPopup.getAttribute('data-side')).toBe('left');
    expect(openPopup.hasAttribute('data-open')).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(onOpenChange).toHaveBeenCalledWith(false, expect.anything());
  });
});
