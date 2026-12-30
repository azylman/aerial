import type { HTMLAttributes, Ref } from 'react';
import { cn } from '../../lib/cn';
import { useAerialTheme, type AerialThemeMode } from '../../lib/useAerialTheme';
import { Button } from '../Button/Button';
import { IconButton } from '../IconButton/IconButton';

export type ThemeToggleVariant = 'icon' | 'pill' | 'segmented';
export type ThemeToggleSize = 'sm' | 'md' | 'touch';

export interface ThemeToggleProps
  extends Omit<HTMLAttributes<HTMLElement>, 'children' | 'onChange'> {
  variant?: ThemeToggleVariant;
  includeAuto?: boolean;
  size?: ThemeToggleSize;
  ref?: Ref<HTMLElement>;
}

const MODE_LABELS: Record<AerialThemeMode, string> = {
  light: 'Light',
  dark: 'Dark',
  auto: 'Auto',
};

const ICON_SIZE_CLASSES: Record<ThemeToggleSize, string> = {
  sm: 'size-3.5',
  md: 'size-4',
  touch: 'size-5',
};

const SEGMENT_SIZE_CLASSES: Record<ThemeToggleSize, string> = {
  sm: 'h-7 px-2.5 text-xs gap-1',
  md: 'h-8 px-3 text-sm gap-1.5',
  touch: 'h-12 px-4 text-base gap-2 touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

function SunIcon({ className }: { className: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={cn('shrink-0', className)}
    >
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </svg>
  );
}

function MoonIcon({ className }: { className: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={cn('shrink-0', className)}
    >
      <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
    </svg>
  );
}

function MonitorIcon({ className }: { className: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={cn('shrink-0', className)}
    >
      <rect x="2" y="3" width="20" height="14" rx="2" />
      <path d="M8 21h8M12 17v4" />
    </svg>
  );
}

function ModeIcon({ mode, size }: { mode: AerialThemeMode; size: ThemeToggleSize }) {
  const iconClass = ICON_SIZE_CLASSES[size];
  if (mode === 'light') return <SunIcon className={iconClass} />;
  if (mode === 'auto') return <MonitorIcon className={iconClass} />;
  return <MoonIcon className={iconClass} />;
}

function getNextMode(
  currentMode: AerialThemeMode,
  resolvedTheme: 'light' | 'dark',
  includeAuto: boolean,
): AerialThemeMode {
  if (!includeAuto) {
    return resolvedTheme === 'dark' ? 'light' : 'dark';
  }
  if (currentMode === 'dark') return 'light';
  if (currentMode === 'light') return 'auto';
  return 'dark';
}

export function ThemeToggle({
  variant = 'icon',
  includeAuto = false,
  size = 'md',
  className,
  'aria-label': ariaLabel,
  title,
  onClick,
  ref,
  ...props
}: ThemeToggleProps) {
  const { theme, resolvedTheme, setTheme } = useAerialTheme();
  const nextMode = getNextMode(theme, resolvedTheme, includeAuto);
  const displayMode: AerialThemeMode = includeAuto ? theme : nextMode;
  const computedActionLabel = ariaLabel ?? `Switch to ${nextMode} theme`;

  if (variant === 'segmented') {
    const options: readonly AerialThemeMode[] = includeAuto
      ? ['light', 'dark', 'auto']
      : ['light', 'dark'];
    return (
      <div
        ref={ref as Ref<HTMLDivElement>}
        role="group"
        aria-label={ariaLabel ?? 'Color theme'}
        title={title}
        data-variant={variant}
        data-size={size}
        data-theme-mode={theme}
        onClick={onClick}
        className={cn(
          'inline-flex shrink-0 items-center gap-0.5 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
          className,
        )}
        {...props}
      >
        {options.map((option) => {
          const isActive = includeAuto ? theme === option : resolvedTheme === option;
          return (
            <button
              key={option}
              type="button"
              aria-pressed={isActive}
              data-mode={option}
              onClick={() => setTheme(option)}
              className={cn(
                'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-full border font-medium whitespace-nowrap transition-[background-color,border-color,box-shadow,color,opacity] duration-200 ease-[var(--ae-ease-spring)] select-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas focus-visible:outline-none motion-reduce:transition-none',
                SEGMENT_SIZE_CLASSES[size],
                isActive
                  ? 'border-[var(--ae-control-segment-border)] bg-[var(--ae-control-segment-bg)] text-ink shadow-[var(--ae-control-segment-shadow)]'
                  : 'border-transparent bg-transparent text-ink-muted hover:text-ink',
              )}
            >
              <ModeIcon mode={option} size={size} />
              <span>{MODE_LABELS[option]}</span>
            </button>
          );
        })}
      </div>
    );
  }

  if (variant === 'pill') {
    const labelMode: AerialThemeMode = includeAuto ? theme : resolvedTheme;
    const pillLabel = ariaLabel ?? `${MODE_LABELS[labelMode]}, switch to ${nextMode} theme`;
    return (
      <Button
        ref={ref as Ref<HTMLButtonElement>}
        variant="secondary"
        size={size}
        aria-label={pillLabel}
        title={title ?? computedActionLabel}
        data-variant={variant}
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
        <ModeIcon mode={labelMode} size={size} />
        <span>{MODE_LABELS[labelMode]}</span>
      </Button>
    );
  }

  return (
    <IconButton
      ref={ref as Ref<HTMLButtonElement>}
      variant="secondary"
      size={size}
      aria-label={computedActionLabel}
      title={title ?? computedActionLabel}
      data-variant={variant}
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
      <ModeIcon mode={displayMode} size={size} />
    </IconButton>
  );
}
