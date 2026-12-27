import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Tooltip } from './Tooltip';

afterEach(cleanup);

describe('Tooltip', () => {
  it('renders popup content when open and forwards positioner and popup className', () => {
    render(
      <Tooltip.Provider delay={0}>
        <Tooltip.Root defaultOpen>
          <Tooltip.Trigger>Info</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner sideOffset={10} className="custom-positioner">
              <Tooltip.Popup className={(state) => (state.open ? 'tip-open' : 'tip-closed')}>
                Restart service safely
              </Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider>,
    );

    expect(screen.getByRole('button', { name: 'Info' })).not.toBeNull();
    const popup = screen.getByText('Restart service safely');
    expect(popup.className).toContain('tip-open');
    expect(document.querySelector('.custom-positioner')).not.toBeNull();
  });

  it('hides popup content when closed', () => {
    render(
      <Tooltip.Provider>
        <Tooltip.Root open={false}>
          <Tooltip.Trigger>Hover me</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup>Hidden tip</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider>,
    );

    expect(screen.queryByText('Hidden tip')).toBeNull();
  });
});
