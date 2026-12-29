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

  it('preserves transitions by default and disables them via animated={false} on Root or Popup', () => {
    const { unmount } = render(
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
    expect(defaultPopup.getAttribute('data-animated')).toBeNull();
    expect(defaultPopup.className).toContain('transition-[opacity,scale]');
    expect(defaultPopup.className).toContain('duration-150');
    expect(defaultPopup.className).toContain('ease-out');
    expect(defaultPopup.className).toContain('data-[starting-style]:');
    expect(defaultPopup.className).toContain('data-[ending-style]:');
    expect(defaultPopup.classList.contains('transition-none')).toBe(false);
    unmount();

    const { unmount: unmountInstant } = render(
      <Tooltip.Provider delay={0}>
        <Tooltip.Root defaultOpen animated={false}>
          <Tooltip.Trigger>Instant</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup data-testid="tip-instant">Instant tip</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider>,
    );
    const instantPopup = screen.getByTestId('tip-instant');
    expect(instantPopup.getAttribute('data-animated')).toBe('false');
    expect(instantPopup.classList.contains('transition-none')).toBe(true);
    expect(instantPopup.className).not.toContain('transition-[');
    expect(instantPopup.className).not.toContain('duration-');
    expect(instantPopup.className).not.toContain('ease-');
    expect(instantPopup.className).not.toContain('data-[starting-style]:');
    expect(instantPopup.className).not.toContain('data-[ending-style]:');
    unmountInstant();

    render(
      <Tooltip.Provider delay={0}>
        <Tooltip.Root defaultOpen>
          <Tooltip.Trigger>Override</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Positioner>
              <Tooltip.Popup animated={false} data-testid="tip-override">
                Override tip
              </Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider>,
    );
    const overridePopup = screen.getByTestId('tip-override');
    expect(overridePopup.getAttribute('data-animated')).toBe('false');
    expect(overridePopup.classList.contains('transition-none')).toBe(true);
    expect(overridePopup.className).not.toContain('transition-[');
  });
});
