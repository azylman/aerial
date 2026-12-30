import { Separator as BaseSeparator } from '@base-ui/react/separator';
import { cn } from '../../lib/cn';

export type SeparatorProps = BaseSeparator.Props;

const SEPARATOR_CLASSES =
  'shrink-0 bg-border data-[orientation=horizontal]:h-px data-[orientation=horizontal]:w-full data-[orientation=vertical]:h-full data-[orientation=vertical]:w-px data-[orientation=vertical]:self-stretch';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

export function Separator({
  orientation = 'horizontal',
  className,
  ...props
}: SeparatorProps) {
  return (
    <BaseSeparator
      orientation={orientation}
      className={mergeClassName(SEPARATOR_CLASSES, className)}
      {...props}
    />
  );
}
