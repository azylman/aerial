import type { ComponentPropsWithRef, MouseEvent } from 'react';
import { cn } from '../../lib/cn';
import { useCopyToClipboard } from '../../lib/useCopyToClipboard';
import { Button } from '../Button/Button';
import { Icon } from '../Icon/Icon';

export interface CopyButtonProps
  extends Omit<ComponentPropsWithRef<'button'>, 'value' | 'children' | 'onCopy'> {
  value: string | (() => string | Promise<string>);
  label?: string;
  copiedLabel?: string;
  failedLabel?: string;
  failedAriaLabel?: string;
  resetDelay?: number;
  touchTarget?: boolean;
  onCopy?: (success: boolean) => void;
}

export function CopyButton({
  value,
  label,
  copiedLabel = 'Copied',
  failedLabel = 'Copy failed',
  failedAriaLabel,
  resetDelay = 2500,
  touchTarget = false,
  onCopy,
  onClick,
  className,
  'aria-label': ariaLabel,
  ...props
}: CopyButtonProps) {
  const { copy, isCopied, isFailed } = useCopyToClipboard(resetDelay);
  const copied = isCopied();
  const failed = isFailed();

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    onClick?.(event);
    if (event.defaultPrevented) {
      return;
    }
    void copy(value).then((success) => {
      onCopy?.(success);
    });
  };

  const icon = <Icon name={copied ? 'check' : failed ? 'x-circle' : 'copy'} size={16} />;
  const statusText = copied ? copiedLabel : failed ? failedLabel : null;
  const statusAriaLabel = copied ? copiedLabel : failed ? (failedAriaLabel ?? failedLabel) : null;
  const stateClasses = cn(
    copied && 'text-ok hover:text-ok',
    failed && 'text-danger hover:text-danger',
    className,
  );
  const liveRegion = (
    <span role="status" aria-live="polite" className="sr-only">
      {statusText ?? ''}
    </span>
  );

  if (label !== undefined) {
    return (
      <>
        <Button
          variant="ghost"
          size="sm"
          touchTarget={touchTarget}
          onClick={handleClick}
          aria-label={statusAriaLabel ?? ariaLabel}
          data-copied={copied ? 'true' : undefined}
          data-failed={failed ? 'true' : undefined}
          className={stateClasses}
          {...props}
        >
          {icon}
          <span>{statusText ?? label}</span>
        </Button>
        {liveRegion}
      </>
    );
  }

  const computedAriaLabel = statusAriaLabel ?? ariaLabel ?? 'Copy to clipboard';

  return (
    <>
      <Button
        iconOnly
        variant="ghost"
        size="sm"
        touchTarget={touchTarget}
        onClick={handleClick}
        aria-label={computedAriaLabel}
        data-copied={copied ? 'true' : undefined}
        data-failed={failed ? 'true' : undefined}
        className={stateClasses}
        {...props}
      >
        {icon}
      </Button>
      {liveRegion}
    </>
  );
}
