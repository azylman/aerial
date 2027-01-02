import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ThemeToggle } from './ThemeToggle';

const originalMatchMedia = Object.getOwnPropertyDescriptor(window, 'matchMedia');

beforeEach(() => {
  Object.defineProperty(window, 'matchMedia', {
    value: () => ({
      matches: true,
      media: '(prefers-color-scheme: dark)',
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }),
    configurable: true,
    writable: true,
  });
  document.cookie = 'theme=; path=/; max-age=0';
  window.localStorage.clear();
  delete document.documentElement.dataset.theme;
  document.documentElement.style.colorScheme = '';
  Reflect.deleteProperty(window, 'AerialTheme');
});

afterEach(() => {
  cleanup();
  document.cookie = 'theme=; path=/; max-age=0';
  window.localStorage.clear();
  if (originalMatchMedia) {
    Object.defineProperty(window, 'matchMedia', originalMatchMedia);
  }
});

describe('ThemeToggle', () => {
  it('renders a locked icon-only 2-way dark/light toggle button', () => {
    const ref = createRef<HTMLButtonElement>();
    render(<ThemeToggle ref={ref} className="custom-toggle" />);

    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    expect(ref.current).toBe(button);
    expect(button.getAttribute('data-icon-only')).toBe('true');
    expect(button.getAttribute('data-touch-target')).toBe('true');
    expect(button.getAttribute('data-variant')).toBe('secondary');
    expect(button.getAttribute('data-size')).toBe('sm');
    expect(button.getAttribute('data-theme-mode')).toBe('dark');
    expect(button.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('sun');
    expect(button.className).toContain('custom-toggle');

    fireEvent.click(button);
    expect(button.getAttribute('aria-label')).toBe('Switch to dark theme');
    expect(button.getAttribute('data-theme-mode')).toBe('light');
    expect(button.querySelector('svg[data-slot="icon"]')?.getAttribute('data-name')).toBe('moon');
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('allows opting out of touchTarget', () => {
    render(<ThemeToggle touchTarget={false} />);
    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    expect(button.getAttribute('data-touch-target')).toBeNull();
  });

  it('composes consumer onClick and respects defaultPrevented', () => {
    const onClick = vi.fn();
    const { rerender } = render(<ThemeToggle onClick={onClick} />);

    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('data-theme-mode')).toBe('light');

    const prevent = vi.fn((event: React.MouseEvent<HTMLButtonElement>) => {
      event.preventDefault();
    });
    rerender(<ThemeToggle onClick={prevent} />);
    fireEvent.click(button);
    expect(prevent).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('data-theme-mode')).toBe('light');
  });
});
