import { useEffect, useRef, useState } from 'react';
import { Banner, Button, CopyButton, Drawer, EmptyState, Spinner, Toolbar } from '@aerial/ui';
import { useDesktopStore } from '../store/desktopStore';

const STICK_TO_BOTTOM_THRESHOLD_PX = 24;

export interface LogDrawerProps {
  readonly onRefresh: () => void;
  readonly onClose: () => void;
  readonly onCopyDiagnostics?: (() => Promise<string>) | undefined;
  readonly onOpenLogFolder?: (() => void) | undefined;
}

export default function LogDrawer({
  onRefresh,
  onClose,
  onCopyDiagnostics,
  onOpenLogFolder,
}: LogDrawerProps) {
  const logsState = useDesktopStore((s) => s.logsState);
  const logOutputRef = useRef<HTMLPreElement>(null);
  const isPinnedToBottomRef = useRef(true);
  const diagTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mountedRef = useRef(true);
  const [diagCopied, setDiagCopied] = useState(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (diagTimerRef.current !== null) {
        clearTimeout(diagTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (logsState.kind !== 'ready') {
      isPinnedToBottomRef.current = true;
      return;
    }
    if (!isPinnedToBottomRef.current) {
      return;
    }
    const el = logOutputRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [logsState]);

  const handleLogScroll = () => {
    const el = logOutputRef.current;
    if (!el) return;
    const distanceFromBottom = el.scrollHeight - el.clientHeight - el.scrollTop;
    isPinnedToBottomRef.current = distanceFromBottom <= STICK_TO_BOTTOM_THRESHOLD_PX;
  };

  const canCopy = logsState.kind === 'ready' && logsState.lines.length > 0;
  const logText = logsState.kind === 'ready' ? logsState.lines.join('\n') : '';

  const handleCopyDiagnostics = async () => {
    if (!onCopyDiagnostics || !navigator.clipboard?.writeText) {
      return;
    }
    try {
      const text = await onCopyDiagnostics();
      await navigator.clipboard.writeText(text);
      if (!mountedRef.current) return;
      setDiagCopied(true);
      if (diagTimerRef.current !== null) {
        clearTimeout(diagTimerRef.current);
      }
      diagTimerRef.current = setTimeout(() => {
        diagTimerRef.current = null;
        setDiagCopied(false);
      }, 1500);
    } catch {
      // Clipboard or diagnostics call may fail in restricted contexts.
    }
  };

  return (
    <Drawer.Root
      open
      modal={false}
      disablePointerDismissal
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
    >
      <Drawer.Portal>
        <Drawer.Popup side="bottom" size="sm" className="max-h-[65vh]">
          <Drawer.Header>
            <Drawer.Title>Activity Logs</Drawer.Title>
            <Drawer.Close
              render={
                <Button variant="ghost" size="sm" aria-label="Close logs">
                  Done
                </Button>
              }
            />
          </Drawer.Header>

          <Drawer.Body className="flex flex-col gap-2.5">
            <Toolbar.Root aria-label="Log actions" className="flex-wrap gap-1.5">
              <Toolbar.Button
                focusableWhenDisabled={false}
                disabled={!canCopy}
                render={
                  <CopyButton
                    value={logText}
                    variant="ghost"
                    size="sm"
                    label="Copy Logs"
                    copiedLabel="Copied"
                    failedLabel="Copy Logs"
                    resetDelay={1500}
                    disabled={!canCopy}
                  />
                }
              />
              {onCopyDiagnostics ? (
                <Toolbar.Button
                  focusableWhenDisabled={false}
                  onClick={() => {
                    void handleCopyDiagnostics();
                  }}
                >
                  {diagCopied ? 'Copied' : 'Copy Diagnostics'}
                </Toolbar.Button>
              ) : null}
              {onOpenLogFolder ? (
                <Toolbar.Button
                  focusableWhenDisabled={false}
                  onClick={onOpenLogFolder}
                >
                  Show in Finder
                </Toolbar.Button>
              ) : null}
              <Toolbar.Button
                focusableWhenDisabled={false}
                onClick={onRefresh}
              >
                Refresh
              </Toolbar.Button>
            </Toolbar.Root>

            {logsState.kind === 'loading' ? (
              <Spinner size="sm" label="Loading logs..." srOnly={false} />
            ) : logsState.kind === 'error' ? (
              <Banner tone="danger" size="sm" role="alert">
                <span className="break-words">{logsState.message}</span>
              </Banner>
            ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
              <pre
                ref={logOutputRef}
                role="log"
                aria-label="Log output"
                className="m-0 max-h-[200px] overflow-auto overscroll-contain rounded-md border border-border bg-scrim p-2 font-mono text-xs leading-snug break-words whitespace-pre-wrap tabular-nums"
                onScroll={handleLogScroll}
              >
                {logText}
              </pre>
            ) : (
              <EmptyState
                variant="inline"
                size="sm"
                title="No log entries yet."
              />
            )}
          </Drawer.Body>
        </Drawer.Popup>
      </Drawer.Portal>
    </Drawer.Root>
  );
}
