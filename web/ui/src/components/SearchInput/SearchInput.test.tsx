import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Kbd } from '../Kbd/Kbd';
import { SearchInput } from './SearchInput';

afterEach(cleanup);

describe('SearchInput', () => {
  it('supports uncontrolled typing, shortcut hiding, and clearing with focus restore', () => {
    const onValueChange = vi.fn();
    const onClear = vi.fn();
    const onChange = vi.fn();
    const ref = createRef<HTMLInputElement>();

    const { container } = render(
      <SearchInput
        ref={ref}
        placeholder="Search..."
        aria-label="Search docs"
        shortcut="⌘K"
        onValueChange={onValueChange}
        onClear={onClear}
        onChange={onChange}
        className="max-w-md"
        inputClassName="tracking-normal"
      />,
    );

    const wrapper = container.querySelector('[data-slot="search-input"]');
    expect(wrapper?.getAttribute('data-size')).toBe('md');
    expect(wrapper?.getAttribute('data-has-value')).toBeNull();
    expect(wrapper?.className).toContain('max-w-md');
    expect(wrapper?.className).not.toContain('duration-150');
    expect(wrapper?.className).toContain('motion-reduce:transition-none');
    expect(wrapper?.className).toContain('[[data-motion=reduced]_&]:transition-none');
    expect(wrapper?.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('search');

    const input = screen.getByRole('searchbox', { name: 'Search docs' });
    expect(ref.current).toBe(input);
    expect(input.className).toContain('tracking-normal');
    expect(input.className).toContain('pointer-coarse:text-base');
    expect(screen.getByText('⌘K').tagName).toBe('KBD');
    expect(screen.queryByRole('button', { name: 'Clear search' })).toBeNull();

    fireEvent.change(input, { target: { value: 'aerial' } });
    expect((input as HTMLInputElement).value).toBe('aerial');
    expect(wrapper?.getAttribute('data-has-value')).toBe('true');
    expect(onValueChange).toHaveBeenCalledWith('aerial');
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('⌘K')).toBeNull();

    const clearBtn = screen.getByRole('button', { name: 'Clear search' });
    expect(clearBtn.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('x');
    expect(clearBtn.className).toContain('pointer-coarse:after:min-h-11');
    expect(clearBtn.className).toContain('pointer-coarse:after:min-w-11');
    fireEvent.click(clearBtn);
    expect((input as HTMLInputElement).value).toBe('');
    expect(onClear).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenLastCalledWith('');
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(document.activeElement).toBe(input);
    expect(screen.getByText('⌘K')).toBeTruthy();
  });

  it('clears a controlled input that relies solely on onChange', () => {
    function ControlledByOnChange() {
      const [query, setQuery] = useState('initial');
      return (
        <SearchInput
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          aria-label="Controlled query"
        />
      );
    }

    render(<ControlledByOnChange />);
    const input = screen.getByRole('searchbox', { name: 'Controlled query' }) as HTMLInputElement;
    expect(input.value).toBe('initial');

    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(input.value).toBe('');
  });

  it('preserves stable callback refs and runs React 19 ref cleanups', () => {
    const cleanupFn = vi.fn();
    const callbackRef = vi.fn(() => cleanupFn);

    const { rerender, unmount } = render(
      <SearchInput value="a" ref={callbackRef} aria-label="Ref test" />,
    );
    expect(callbackRef).toHaveBeenCalledTimes(1);
    expect(cleanupFn).not.toHaveBeenCalled();

    rerender(<SearchInput value="ab" ref={callbackRef} aria-label="Ref test" />);
    expect(callbackRef).toHaveBeenCalledTimes(1);
    expect(cleanupFn).not.toHaveBeenCalled();

    unmount();
    expect(cleanupFn).toHaveBeenCalledTimes(1);
  });

  it('supports controlled value, callback ref, sm size, and Kbd shortcut passthrough', () => {
    const onValueChange = vi.fn();
    const callbackRef = vi.fn();

    const { container, rerender } = render(
      <SearchInput
        ref={callbackRef}
        value="query"
        size="md"
        clearLabel="Reset query"
        onValueChange={onValueChange}
        aria-label="Filter items"
      />,
    );

    const input = screen.getByRole('searchbox', { name: 'Filter items' });
    expect(callbackRef).toHaveBeenCalledWith(input);

    const wrapper = container.querySelector('[data-slot="search-input"]');
    expect(wrapper?.getAttribute('data-size')).toBe('md');

    fireEvent.change(input, { target: { value: 'next' } });
    expect((input as HTMLInputElement).value).toBe('query');
    expect(onValueChange).toHaveBeenCalledWith('next');

    fireEvent.click(screen.getByRole('button', { name: 'Reset query' }));
    expect((input as HTMLInputElement).value).toBe('query');
    expect(onValueChange).toHaveBeenLastCalledWith('');

    rerender(
      <SearchInput
        value=""
        size="sm"
        shortcut={<Kbd>/</Kbd>}
        aria-label="Filter items"
      />,
    );
    const kbd = screen.getByText('/');
    expect(kbd.tagName).toBe('KBD');
    expect(kbd.parentElement?.tagName).toBe('SPAN');

    rerender(<SearchInput value="" size="sm" shortcut="" aria-label="Filter items" />);
    expect(container.querySelector('[data-slot="shortcut"]')).toBeNull();

    rerender(<SearchInput value="" size="sm" shortcut="K" aria-label="Filter items" />);
    const renderedKbd = screen.getByText('K');
    expect(renderedKbd.tagName).toBe('KBD');
  });

  it('hides clear button when disabled or readOnly', () => {
    const { rerender } = render(
      <SearchInput defaultValue="locked" disabled aria-label="Disabled search" />,
    );
    expect(screen.queryByRole('button', { name: 'Clear search' })).toBeNull();

    rerender(<SearchInput defaultValue="readonly" readOnly aria-label="Readonly search" />);
    expect(screen.queryByRole('button', { name: 'Clear search' })).toBeNull();
  });

  it('supports touchTarget on wrapper, input, and clear button', () => {
    const { container } = render(
      <SearchInput defaultValue="query" size="sm" touchTarget aria-label="Touch search" />,
    );
    const wrapper = container.querySelector('[data-slot="search-input"]');
    const input = screen.getByRole('searchbox', { name: 'Touch search' });
    const clearBtn = screen.getByRole('button', { name: 'Clear search' });
    expect(wrapper?.getAttribute('data-touch-target')).toBe('true');
    expect(wrapper?.className).toContain('min-h-12');
    expect(input.className).toContain('text-base');
    expect(clearBtn.getAttribute('data-touch-target')).toBe('true');
    expect(clearBtn.className).toContain('after:min-h-12');
    expect(clearBtn.className).toContain('after:min-w-12');
  });
});
