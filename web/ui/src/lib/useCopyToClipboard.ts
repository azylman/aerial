import { useCallback, useEffect, useRef, useState } from 'react';

const DEFAULT_ID = 'default';

export interface CopyToClipboardResult<T extends string | number = string> {
  readonly copiedId: T | null;
  readonly copyFailedId: T | null;
  readonly copy: (text: string, id?: T) => Promise<boolean>;
  readonly isCopied: (id?: T) => boolean;
  readonly isFailed: (id?: T) => boolean;
}

export function useCopyToClipboard<T extends string | number = string>(
  resetDelay = 2500,
): CopyToClipboardResult<T> {
  const [copiedId, setCopiedId] = useState<T | null>(null);
  const [copyFailedId, setCopyFailedId] = useState<T | null>(null);
  const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timeoutRef.current !== null) {
        clearTimeout(timeoutRef.current);
      }
    };
  }, []);

  const copy = useCallback(
    async (text: string, id?: T): Promise<boolean> => {
      const targetId = (id ?? DEFAULT_ID) as T;
      if (timeoutRef.current !== null) {
        clearTimeout(timeoutRef.current);
        timeoutRef.current = null;
      }
      try {
        if (!navigator.clipboard?.writeText) {
          throw new Error('Clipboard API not available');
        }
        await navigator.clipboard.writeText(text);
        setCopyFailedId(null);
        setCopiedId(targetId);
        timeoutRef.current = setTimeout(() => {
          setCopiedId(null);
          timeoutRef.current = null;
        }, resetDelay);
        return true;
      } catch {
        setCopiedId(null);
        setCopyFailedId(targetId);
        timeoutRef.current = setTimeout(() => {
          setCopyFailedId(null);
          timeoutRef.current = null;
        }, resetDelay);
        return false;
      }
    },
    [resetDelay],
  );

  const isCopied = useCallback(
    (id?: T): boolean => copiedId === ((id ?? DEFAULT_ID) as T),
    [copiedId],
  );

  const isFailed = useCallback(
    (id?: T): boolean => copyFailedId === ((id ?? DEFAULT_ID) as T),
    [copyFailedId],
  );

  return { copiedId, copyFailedId, copy, isCopied, isFailed };
}
