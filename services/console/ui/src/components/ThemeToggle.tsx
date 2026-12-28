import { Button, cn } from '@aerial/ui';
import { memo, useEffect, useState } from 'react';
import { applyTheme, initTheme, nextTheme, subscribeTheme, type ThemeMode } from '../lib/theme';
import { Icon } from './Icon';

export interface ThemeToggleProps {
  readonly className?: string;
}

/** Shared light/dark toggle synced across apps via the parent-domain theme cookie. */
export const ThemeToggle = memo(function ThemeToggle({ className }: ThemeToggleProps) {
  const [theme, setTheme] = useState<ThemeMode>(() => initTheme());
  // Another tab, or another app on the shared cookie domain, changed the theme: follow it live.
  useEffect(() => subscribeTheme(setTheme), []);

  return (
    <Button
      variant="secondary"
      size="sm"
      className={cn(
        'theme-toggle-btn h-auto min-h-7 gap-1.5 rounded-full border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] px-2.5 py-1 font-[family-name:var(--font-mono)] text-[11px] font-semibold leading-none text-ink transition-[background-color,border-color,color] duration-150 ease-out hover:border-[var(--card-border-hover)] hover:bg-surface hover:text-ink motion-reduce:transition-none',
        className,
      )}
      aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
      title={theme === 'dark' ? 'Switch to light theme (Polar Slate)' : 'Switch to dark theme (Catppuccin Mocha)'}
      onClick={() => {
        const next = nextTheme(theme);
        applyTheme(next);
        setTheme(next);
      }}
    >
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={14} />
      <span className="theme-toggle-label tabular-nums">{theme === 'dark' ? 'Light' : 'Dark'}</span>
    </Button>
  );
});
