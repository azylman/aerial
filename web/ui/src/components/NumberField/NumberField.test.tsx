import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NumberField } from './NumberField';

afterEach(cleanup);

describe('NumberField', () => {
  it('increments and decrements numeric value with inherited md size', () => {
    const onValueChange = vi.fn();
    render(
      <NumberField.Root
        defaultValue={5}
        min={0}
        max={10}
        step={1}
        onValueChange={onValueChange}
        className="custom-root"
      >
        <NumberField.ScrubArea className="custom-scrub">
          <span>Count</span>
          <NumberField.ScrubAreaCursor className="custom-cursor" />
        </NumberField.ScrubArea>
        <NumberField.Group className="custom-group">
          <NumberField.Decrement className="custom-dec" />
          <NumberField.Input aria-label="Count" className="custom-input" />
          <NumberField.Increment className="custom-inc" />
        </NumberField.Group>
      </NumberField.Root>,
    );

    const input = screen.getByRole('textbox', { name: 'Count' }) as HTMLInputElement;
    expect(input.value).toBe('5');
    expect(input.getAttribute('data-size')).toBe('md');
    expect(input.className).toContain('tabular-nums');
    expect(document.querySelector('.custom-root')?.getAttribute('data-size')).toBe('md');
    expect(document.querySelector('.custom-group')?.getAttribute('data-size')).toBe('md');
    expect(document.querySelector('.custom-scrub')).not.toBeNull();

    const decBtn = screen.getByRole('button', { name: 'Decrease' });
    const incBtn = screen.getByRole('button', { name: 'Increase' });
    expect(decBtn.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('minus');
    expect(incBtn.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('plus');

    fireEvent.click(incBtn);
    expect(input.value).toBe('6');
    expect(onValueChange).toHaveBeenCalledWith(6, expect.anything());

    fireEvent.click(decBtn);
    expect(input.value).toBe('5');
  });

  it('supports sm size, overrides, custom stepper content, render prop, and callback classNames', () => {
    render(
      <NumberField.Root
        size="sm"
        defaultValue={2}
        className={(s) => (s.disabled ? 'r-dis' : 'r-en')}
      >
        <NumberField.ScrubArea className={() => 'scrub-cb'}>
          <span>Retries</span>
          <NumberField.ScrubAreaCursor>
            <span>↔</span>
          </NumberField.ScrubAreaCursor>
        </NumberField.ScrubArea>
        <NumberField.Group className={() => 'grp-cb'}>
          <NumberField.Decrement render={<button type="button" className="dec-r">-</button>} />
          <NumberField.Input aria-label="Retries" className={() => 'inp-cb'} />
          <NumberField.Increment size="md" aria-label="Add one">
            <span>+1</span>
          </NumberField.Increment>
        </NumberField.Group>
      </NumberField.Root>,
    );

    const input = screen.getByRole('textbox', { name: 'Retries' });
    expect(input.getAttribute('data-size')).toBe('sm');
    expect(document.querySelector('.r-en')?.className).toContain('flex-col');
    expect(document.querySelector('.scrub-cb')?.className).toContain('cursor-ew-resize');
    expect(document.querySelector('.grp-cb')?.className).toContain('rounded-md');
    expect(document.querySelector('.inp-cb')?.className).toContain('tabular-nums');
    expect(document.querySelector('.dec-r')?.className).toBe('dec-r');
    expect(screen.getByRole('button', { name: 'Add one' }).getAttribute('data-size')).toBe('md');
  });

  it('propagates NumberField.Group size to children and sets overlay z-index on scrub cursor', () => {
    render(
      <NumberField.Root defaultValue={3}>
        <NumberField.ScrubArea>
          <span>Delay</span>
          <NumberField.ScrubAreaCursor data-testid="scrub-cursor" />
        </NumberField.ScrubArea>
        <NumberField.Group size="sm" data-testid="small-group">
          <NumberField.Decrement />
          <NumberField.Input aria-label="Delay" />
          <NumberField.Increment size="md" aria-label="Increase delay" />
        </NumberField.Group>
      </NumberField.Root>,
    );

    expect(screen.getByTestId('small-group').getAttribute('data-size')).toBe('sm');
    expect(screen.getByRole('button', { name: 'Decrease' }).getAttribute('data-size')).toBe('sm');
    expect(screen.getByRole('textbox', { name: 'Delay' }).getAttribute('data-size')).toBe('sm');
    expect(screen.getByRole('button', { name: 'Increase delay' }).getAttribute('data-size')).toBe('md');

    const scrubArea = screen.getByText('Delay').closest('span') as HTMLElement;
    const origRequestPointerLock = HTMLElement.prototype.requestPointerLock;
    HTMLElement.prototype.requestPointerLock = async () => {};
    try {
      fireEvent.pointerDown(scrubArea, { clientX: 50, clientY: 50, button: 0, pointerType: 'mouse' });
      const cursor = screen.getByTestId('scrub-cursor');
      expect(cursor.className).toContain('z-[var(--ae-z-tooltip)]');
      expect(cursor.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 26 14');
      fireEvent.pointerUp(window);
    } finally {
      HTMLElement.prototype.requestPointerLock = origRequestPointerLock;
    }
  });

  it('gates 48px touch sizing strictly on explicit touchTarget with per-control overrides', () => {
    render(
      <>
        <NumberField.Root defaultValue={1}>
          <NumberField.Group data-testid="default-group">
            <NumberField.Decrement aria-label="Default decrease" />
            <NumberField.Input aria-label="Default count" />
            <NumberField.Increment aria-label="Default increase" />
          </NumberField.Group>
        </NumberField.Root>
        <NumberField.Root defaultValue={2} touchTarget data-testid="touch-root">
          <NumberField.Group data-testid="touch-group">
            <NumberField.Decrement aria-label="Touch decrease" />
            <NumberField.Input aria-label="Touch count" />
            <NumberField.Increment touchTarget={false} aria-label="Override increase" />
          </NumberField.Group>
        </NumberField.Root>
      </>,
    );

    const defaultGroup = screen.getByTestId('default-group');
    expect(defaultGroup.className).toContain('h-9');
    expect(defaultGroup.className).not.toContain('pointer-coarse:h-11');
    expect(defaultGroup.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(screen.getByRole('textbox', { name: 'Default count' }).className).toContain('pointer-coarse:text-base');
    const defaultDec = screen.getByRole('button', { name: 'Default decrease' });
    const defaultInc = screen.getByRole('button', { name: 'Default increase' });
    expect(defaultDec.className).not.toContain('pointer-coarse:min-h-11');
    expect(defaultDec.className).not.toContain('pointer-coarse:min-w-11');
    expect(defaultInc.className).not.toContain('pointer-coarse:min-h-11');
    expect(defaultInc.className).not.toContain('pointer-coarse:min-w-11');
    expect(defaultInc.className).toContain('[[data-motion=reduced]_&]:transition-none');

    const touchRoot = screen.getByTestId('touch-root');
    const touchGroup = screen.getByTestId('touch-group');
    const touchDec = screen.getByRole('button', { name: 'Touch decrease' });
    const touchInput = screen.getByRole('textbox', { name: 'Touch count' });
    const overrideInc = screen.getByRole('button', { name: 'Override increase' });
    expect(touchRoot.getAttribute('data-touch-target')).toBe('true');
    expect(touchGroup.getAttribute('data-touch-target')).toBe('true');
    expect(touchGroup.className).toContain('h-12');
    expect(touchInput.getAttribute('data-touch-target')).toBe('true');
    expect(touchInput.className).toContain('text-base');
    expect(touchDec.getAttribute('data-touch-target')).toBe('true');
    expect(touchDec.className).toContain('min-h-12');
    expect(touchDec.className).toContain('min-w-12');
    expect(overrideInc.getAttribute('data-touch-target')).toBeNull();
    expect(overrideInc.className).not.toContain('min-h-12');
    expect(overrideInc.className).not.toContain('pointer-coarse:min-h-11');
    expect(overrideInc.className).not.toContain('pointer-coarse:min-w-11');
  });
});
