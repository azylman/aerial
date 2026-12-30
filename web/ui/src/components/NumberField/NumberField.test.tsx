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

    fireEvent.click(screen.getByRole('button', { name: 'Increase' }));
    expect(input.value).toBe('6');
    expect(onValueChange).toHaveBeenCalledWith(6, expect.anything());

    fireEvent.click(screen.getByRole('button', { name: 'Decrease' }));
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
    expect(document.querySelector('.r-en')).not.toBeNull();
    expect(document.querySelector('.scrub-cb')).not.toBeNull();
    expect(document.querySelector('.grp-cb')).not.toBeNull();
    expect(document.querySelector('.inp-cb')).not.toBeNull();
    expect(document.querySelector('.dec-r')?.className).toBe('dec-r');
    expect(screen.getByRole('button', { name: 'Add one' }).getAttribute('data-size')).toBe('md');
  });
});
