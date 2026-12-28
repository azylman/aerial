import { IconButton, cn } from '@aerial/ui';
import { applyTheme, nextTheme, type ThemeMode } from '../theme';

export interface ThemeToggleProps {
  readonly theme: ThemeMode;
  readonly onThemeChange: (next: ThemeMode) => void;
  readonly className?: string;
}

const SUN_ICON = (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <circle cx="12" cy="12" r="4" stroke="currentColor" strokeWidth="1.75" />
    <path
      d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M4.93 19.07l1.41-1.41m11.32-11.32 1.41-1.41"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
    />
  </svg>
);

const MOON_ICON = (
  <svg aria-hidden="true" className="size-4" viewBox="0 0 24 24" fill="none">
    <path
      d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79Z"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

export function ThemeToggle({ theme, onThemeChange, className }: ThemeToggleProps) {
  const next = nextTheme(theme);
  const label = next === 'light' ? 'Switch to light theme' : 'Switch to dark theme';

  return (
    <IconButton
      variant="secondary"
      size="sm"
      aria-label={label}
      title={label}
      className={cn('shrink-0', className)}
      onClick={() => {
        applyTheme(next);
        onThemeChange(next);
      }}
    >
      {theme === 'dark' ? SUN_ICON : MOON_ICON}
    </IconButton>
  );
}
