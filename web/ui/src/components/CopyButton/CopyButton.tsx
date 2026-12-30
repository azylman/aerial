import type { ComponentPropsWithRef, MouseEvent } from 'react';
import { cn } from '../../lib/cn';
import { useCopyToClipboard } from '../../lib/useCopyToClipboard';
import { Button } from '../Button/Button';
import { IconButton } from '../IconButton/IconButton';

export type CopyButtonVariant = 'ghost' | 'secondary';
export type CopyButtonSize = 'sm' | 'md';

export interface CopyButtonProps
  extends Omit<ComponentPropsWithRef<'button'>, 'value' | 'children' | 'onCopy'> {
  value: string | (() => string | Promise<string>);
  variant?: CopyButtonVariant;
  size?: CopyButtonSize;
  label?: string;
  copiedLabel?: string;
  failedLabel?: string;
  failedAriaLabel?: string;
  resetDelay?: number;
  onCopy?: (success: boolean) => void;
}

function CopyIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
      <rect
        x="9"
        y="9"
        width="11"
        height="11"
        rx="2"
        stroke="currentColor"
        strokeWidth="1.75"
      />
      <path
        d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function CheckIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
      <path
        d="m5 12.5 4.5 4.5L19 7"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function ErrorIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="1.75" />
      <path
        d="m15 9-6 6m0-6 6 6"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function CopyButton({
  value,
  variant = 'ghost',
  size = 'md',
  label,
  copiedLabel = 'Copied',
  failedLabel = 'Copy failed',
  failedAriaLabel,
  resetDelay = 2500,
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

  const icon = copied ? <CheckIcon /> : failed ? <ErrorIcon /> : <CopyIcon />;
  const statusText = copied ? copiedLabel : failed ? failedLabel : null;
  const statusAriaLabel = copied ? copiedLabel : failed ? (failedAriaLabel ?? failedLabel) : null;
  const stateClasses = cn(
    copied && 'text-ok hover:text-ok',
    failed && 'text-danger hover:text-danger',
    className,
  );

  if (label !== undefined) {
    return (
      <Button
        variant={variant}
        size={size}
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
    );
  }

  const computedAriaLabel = statusAriaLabel ?? ariaLabel ?? 'Copy to clipboard';

  return (
    <IconButton
      variant={variant}
      size={size}
      onClick={handleClick}
      aria-label={computedAriaLabel}
      data-copied={copied ? 'true' : undefined}
      data-failed={failed ? 'true' : undefined}
      className={stateClasses}
      {...props}
    >
      {icon}
    </IconButton>
  );
}
