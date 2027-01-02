import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Tooltip } from './Tooltip';

afterEach(cleanup);

describe('Tooltip', () => {
  it('renders popup content with default sideOffset and merges positioner and popup className', () => {
    render(
      <Tooltip.Provider delay={0}>
        <Tooltip.Root defaultOpen>
          <Tooltip.Trigger>Info</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner className="custom-positioner">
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

  it('applies transitions by default on popup', () => {
    render(
      <Tooltip.Provider delay={0}>
        <Tooltip.Root defaultOpen>
          <Tooltip.Trigger>Default</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner disableAnchorTracking>
              <Tooltip.Popup data-testid="tip-default">Default tip</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider>,
    );
    const defaultPopup = screen.getByTestId('tip-default');
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).not.toContain('duration-150');
    expect(defaultPopup.className).toContain('ease-out');
    expect(defaultPopup.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
  });
});
