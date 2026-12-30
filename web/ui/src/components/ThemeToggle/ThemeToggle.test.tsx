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
  it('renders icon variant as a 2-way dark/light toggle by default', () => {
    const ref = createRef<HTMLElement>();
    render(<ThemeToggle ref={ref} className="custom-toggle" />);

    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    expect(ref.current).toBe(button);
    expect(button.getAttribute('data-variant')).toBe('icon');
    expect(button.getAttribute('data-size')).toBe('md');
    expect(button.getAttribute('data-theme-mode')).toBe('dark');
    expect(button.className).toContain('custom-toggle');

    fireEvent.click(button);
    expect(button.getAttribute('aria-label')).toBe('Switch to dark theme');
    expect(button.getAttribute('data-theme-mode')).toBe('light');
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('cycles dark -> light -> auto -> dark when includeAuto is true', () => {
    render(<ThemeToggle includeAuto size="sm" />);

    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    expect(button.getAttribute('data-size')).toBe('sm');

    fireEvent.click(button);
    expect(button.getAttribute('data-theme-mode')).toBe('light');
    expect(button.getAttribute('aria-label')).toBe('Switch to auto theme');

    fireEvent.click(button);
    expect(button.getAttribute('data-theme-mode')).toBe('auto');
    expect(button.getAttribute('aria-label')).toBe('Switch to dark theme');

    fireEvent.click(button);
    expect(button.getAttribute('data-theme-mode')).toBe('dark');
  });

  it('renders pill variant with label-in-name aria-label and cycles cleanly', () => {
    const onClick = vi.fn();
    render(<ThemeToggle variant="pill" includeAuto size="touch" onClick={onClick} />);

    const button = screen.getByRole('button', { name: 'Dark, switch to light theme' });
    expect(button.getAttribute('data-variant')).toBe('pill');
    expect(button.textContent).toContain('Dark');

    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(button.textContent).toContain('Light');
    expect(button.getAttribute('aria-label')).toBe('Light, switch to auto theme');

    fireEvent.click(button);
    expect(button.textContent).toContain('Auto');
    expect(button.getAttribute('aria-label')).toBe('Auto, switch to dark theme');
  });

  it('composes consumer onClick in icon variant and respects defaultPrevented', () => {
    const onClick = vi.fn();
    const { rerender } = render(<ThemeToggle onClick={onClick} />);

    const button = screen.getByRole('button', { name: 'Switch to light theme' });
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('data-theme-mode')).toBe('light');

    const prevent = vi.fn((event: React.MouseEvent<HTMLElement>) => {
      event.preventDefault();
    });
    rerender(<ThemeToggle onClick={prevent} />);
    fireEvent.click(button);
    expect(prevent).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('data-theme-mode')).toBe('light');
  });

  it('renders segmented variant with 2 or 3 options and updates aria-pressed', () => {
    const { rerender } = render(<ThemeToggle variant="segmented" />);
    expect(screen.getByRole('group', { name: 'Color theme' })).toBeTruthy();
    expect(screen.getAllByRole('button')).toHaveLength(2);
    expect(screen.getByRole('button', { name: 'Dark' }).getAttribute('aria-pressed')).toBe('true');

    fireEvent.click(screen.getByRole('button', { name: 'Light' }));
    expect(screen.getByRole('button', { name: 'Light' }).getAttribute('aria-pressed')).toBe('true');
    expect(document.documentElement.dataset.theme).toBe('light');

    rerender(<ThemeToggle variant="segmented" includeAuto aria-label="Theme mode" />);
    expect(screen.getByRole('group', { name: 'Theme mode' })).toBeTruthy();
    expect(screen.getAllByRole('button')).toHaveLength(3);

    fireEvent.click(screen.getByRole('button', { name: 'Auto' }));
    expect(screen.getByRole('button', { name: 'Auto' }).getAttribute('aria-pressed')).toBe('true');
  });
});
