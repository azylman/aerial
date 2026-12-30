import { useCallback, useEffect, useRef, useState } from 'react';

const DEFAULT_ID = 'default';

export interface CopyToClipboardResult<T extends string | number = string> {
  readonly copiedId: T | null;
  readonly copyFailedId: T | null;
  readonly copy: (text: string | (() => string | Promise<string>), id?: T) => Promise<boolean>;
  readonly isCopied: (id?: T) => boolean;
  readonly isFailed: (id?: T) => boolean;
}

export function useCopyToClipboard<T extends string | number = string>(
  resetDelay = 2500,
): CopyToClipboardResult<T> {
  const [copiedId, setCopiedId] = useState<T | null>(null);
  const [copyFailedId, setCopyFailedId] = useState<T | null>(null);
  const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const requestIdRef = useRef(0);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (timeoutRef.current !== null) {
        clearTimeout(timeoutRef.current);
        timeoutRef.current = null;
      }
    };
  }, []);

  const clearPendingTimeout = useCallback(() => {
    if (timeoutRef.current !== null) {
      clearTimeout(timeoutRef.current);
      timeoutRef.current = null;
    }
  }, []);

  const copy = useCallback(
    async (text: string | (() => string | Promise<string>), id?: T): Promise<boolean> => {
      const targetId = (id ?? DEFAULT_ID) as T;
      const requestId = ++requestIdRef.current;
      clearPendingTimeout();
      try {
        if (typeof text === 'function') {
          if (
            typeof ClipboardItem !== 'undefined' &&
            typeof navigator.clipboard?.write === 'function'
          ) {
            const blobPromise = Promise.resolve()
              .then(() => text())
              .then((resolved) => {
                if (!mountedRef.current || requestId !== requestIdRef.current) {
                  throw new Error('Stale copy request');
                }
                if (!resolved || resolved.length === 0) {
                  throw new Error('Clipboard value is empty');
                }
                return new Blob([resolved], { type: 'text/plain' });
              });
            await navigator.clipboard.write([new ClipboardItem({ 'text/plain': blobPromise })]);
          } else {
            const resolved = await text();
            if (!mountedRef.current || requestId !== requestIdRef.current) {
              return false;
            }
            if (!resolved || resolved.length === 0) {
              throw new Error('Clipboard value is empty');
            }
            if (!navigator.clipboard?.writeText) {
              throw new Error('Clipboard API not available');
            }
            await navigator.clipboard.writeText(resolved);
          }
        } else {
          if (!navigator.clipboard?.writeText) {
            throw new Error('Clipboard API not available');
          }
          await navigator.clipboard.writeText(text);
        }
        if (!mountedRef.current || requestId !== requestIdRef.current) {
          return true;
        }
        clearPendingTimeout();
        setCopyFailedId(null);
        setCopiedId(targetId);
        timeoutRef.current = setTimeout(() => {
          setCopiedId(null);
          timeoutRef.current = null;
        }, resetDelay);
        return true;
      } catch {
        if (!mountedRef.current || requestId !== requestIdRef.current) {
          return false;
        }
        clearPendingTimeout();
        setCopiedId(null);
        setCopyFailedId(targetId);
        timeoutRef.current = setTimeout(() => {
          setCopyFailedId(null);
          timeoutRef.current = null;
        }, resetDelay);
        return false;
      }
    },
    [clearPendingTimeout, resetDelay],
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
