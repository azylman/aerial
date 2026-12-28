import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../Button/Button';
import { PortalContainerProvider } from '../../lib/PortalContainer';
import { Popover } from './Popover';

afterEach(cleanup);

function Example({ popupProps = {} }: { popupProps?: Record<string, unknown> }) {
  return (
    <Popover.Root>
      <Popover.Trigger>Open menu</Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner className="custom-positioner">
          <Popover.Popup {...popupProps}>
            <Popover.Arrow className={(s) => (s.open ? 'arrow-open' : 'arrow-closed')} />
            <Popover.Title className="custom-title">Display</Popover.Title>
            <Popover.Description className={() => 'custom-desc'}>Adjust brightness</Popover.Description>
            <Popover.Close />
            <Popover.Close>Done</Popover.Close>
            <Popover.Close className="x" render={<Button size="sm">Cancel</Button>} />
            <Popover.Close aria-label="Dismiss now" />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}

describe('Popover', () => {
  it('opens via trigger, renders parts, and closes via icon close', () => {
    render(<Example />);
    expect(screen.queryByText('Display')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    expect(screen.getByText('Display').className).toContain('custom-title');
    expect(screen.getByText('Adjust brightness').className).toContain('custom-desc');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Done' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Dismiss now' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Close popover' }));
    expect(screen.queryByText('Display')).toBeNull();
  });

  it('dismisses on Escape and outside click', () => {
    render(<Example />);
    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(screen.queryByText('Display')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    expect(screen.getByText('Display')).toBeTruthy();
    fireEvent.pointerDown(document.body);
    fireEvent.mouseDown(document.body);
    fireEvent.click(document.body);
    expect(screen.queryByText('Display')).toBeNull();
  });

  it('sets data-prevent-screen-swipe by default and allows override', () => {
    const { unmount } = render(<Example />);
    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    expect(document.querySelector('[data-prevent-screen-swipe="true"]')).not.toBeNull();
    unmount();

    render(<Example popupProps={{ 'data-prevent-screen-swipe': 'false', className: 'p' }} />);
    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    expect(document.querySelector('[data-prevent-screen-swipe="false"]')).not.toBeNull();
    expect(document.querySelector('[data-prevent-screen-swipe="true"]')).toBeNull();
  });

  it('applies string and function popup classNames', () => {
    render(<Example popupProps={{ className: (s: { open: boolean }) => (s.open ? 'is-open' : '') }} />);
    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    expect(document.querySelector('.is-open')).not.toBeNull();
  });

  it('honors explicit and context portal containers', () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    render(
      <Popover.Root open>
        <Popover.Portal container={host}>
          <Popover.Positioner sideOffset={2}>
            <Popover.Popup>
              <Popover.Title>Hosted</Popover.Title>
            </Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>,
    );
    expect(host.textContent).toContain('Hosted');
    cleanup();

    const ctxHost = document.createElement('div');
    document.body.appendChild(ctxHost);
    render(
      <PortalContainerProvider container={ctxHost}>
        <Popover.Root open>
          <Popover.Portal>
            <Popover.Positioner>
              <Popover.Popup>
                <Popover.Title>Ctx</Popover.Title>
              </Popover.Popup>
            </Popover.Positioner>
          </Popover.Portal>
        </Popover.Root>
      </PortalContainerProvider>,
    );
    expect(ctxHost.textContent).toContain('Ctx');
  });
});
