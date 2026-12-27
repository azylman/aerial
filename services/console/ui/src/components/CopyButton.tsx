import { cn, CopyButton as UiCopyButton } from '@aerial/ui';
import { memo, useCallback, useEffect, useRef, useState } from 'react';

/** How long the button shows its copied state (copyCronPrompt's revert delay). */
export const COPIED_MS = 1800;

export interface CopyButtonProps {
  /** Text written to the clipboard; an empty string makes the click a no-op. */
  readonly text: string;
  readonly ariaLabel: string;
  readonly className: string;
}

/**
 * Console wrapper around @aerial/ui CopyButton preserving legacy COPY/COPIED labels, the
 * 1800ms revert delay, empty-text no-op guard, warning log on failure, and the `.copied` class
 * used by unmigrated feature stylesheets.
 */
export const CopyButton = memo(function CopyButton({ text, ariaLabel, className }: CopyButtonProps) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(
    () => () => {
      if (timer.current !== null) clearTimeout(timer.current);
    },
    [],
  );

  const handleCopy = useCallback((success: boolean): void => {
    if (!success) {
      console.warn('Clipboard write failed');
      return;
    }
    setCopied(true);
    if (timer.current !== null) clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      timer.current = null;
      setCopied(false);
    }, COPIED_MS);
  }, []);

  return (
    <UiCopyButton
      value={text}
      variant="ghost"
      size="sm"
      label="COPY"
      copiedLabel="COPIED"
      failedLabel="COPY"
      failedAriaLabel={ariaLabel}
      resetDelay={COPIED_MS}
      aria-label={ariaLabel}
      className={cn('h-auto [&>svg]:size-[1em]', className, copied && 'copied')}
      onClick={(event) => {
        if (!text) event.preventDefault();
      }}
      onCopy={handleCopy}
    />
  );
});
