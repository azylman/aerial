import type { HTMLAttributes, Ref } from 'react';
import { useAerialTheme } from '../../lib/useAerialTheme';
import { Button } from '../Button/Button';
import { Icon } from '../Icon/Icon';

export type ThemeToggleProps = Omit<HTMLAttributes<HTMLButtonElement>, 'children' | 'onChange'> & {
  ref?: Ref<HTMLButtonElement>;
  touchTarget?: boolean;
};

export function ThemeToggle({
  className,
  'aria-label': ariaLabel,
  title,
  touchTarget = true,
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
      touchTarget={touchTarget}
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
      {nextMode === 'light' ? <Icon name="sun" size={14} /> : <Icon name="moon" size={14} />}
    </Button>
  );
}
