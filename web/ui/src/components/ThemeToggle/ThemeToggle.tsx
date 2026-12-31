import type { HTMLAttributes, Ref } from 'react';
import { useAerialTheme } from '../../lib/useAerialTheme';
import { Button } from '../Button/Button';

export type ThemeToggleProps = Omit<HTMLAttributes<HTMLButtonElement>, 'children' | 'onChange'> & {
  ref?: Ref<HTMLButtonElement>;
};

function SunIcon() {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className="size-3.5 shrink-0"
    >
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </svg>
  );
}

function MoonIcon() {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className="size-3.5 shrink-0"
    >
      <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
    </svg>
  );
}

export function ThemeToggle({
  className,
  'aria-label': ariaLabel,
  title,
  onClick,
  ref,
  ...props
}: ThemeToggleProps) {
  const { theme, resolvedTheme, setTheme } = useAerialTheme();
  const nextMode = resolvedTheme === 'dark' ? 'light' : 'dark';
  const computedActionLabel = ariaLabel ?? `Switch to ${nextMode} theme`;

  return (
    <Button
      iconOnly
      ref={ref}
      variant="secondary"
      size="sm"
      aria-label={computedActionLabel}
      title={title ?? computedActionLabel}
      data-theme-mode={theme}
      className={className}
      {...props}
      onClick={(event) => {
        onClick?.(event);
        if (!event.defaultPrevented) {
          setTheme(nextMode);
        }
      }}
    >
      {nextMode === 'light' ? <SunIcon /> : <MoonIcon />}
    </Button>
  );
}
