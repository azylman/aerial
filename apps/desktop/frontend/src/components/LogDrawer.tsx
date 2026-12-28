import { useEffect, useRef, useState } from 'react';
import { Button, CopyButton, Drawer, EmptyState, Spinner, Toolbar } from '@aerial/ui';

const TOOLBAR_SECONDARY_BTN_CLASSES =
  'h-7 border-border bg-surface-elevated px-2.5 text-xs text-ink hover:border-accent/50 hover:bg-surface hover:text-ink data-[copied=true]:text-ok data-[copied=true]:hover:text-ok data-[failed=true]:text-danger data-[failed=true]:hover:text-danger';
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
          <Drawer.Header className="px-4 py-2.5">
            <Drawer.Title className="text-[13px] font-semibold leading-snug">
              Activity Logs
            </Drawer.Title>
            <Drawer.Close
              render={
                <Button variant="ghost" size="sm" aria-label="Close logs">
                  Done
                </Button>
              }
            />
          </Drawer.Header>

          <Drawer.Body className="flex flex-col gap-2.5 px-4 py-3 text-xs leading-normal">
            <Toolbar.Root
              aria-label="Log actions"
              className="flex-wrap gap-1.5 rounded-none border-0 bg-transparent p-0"
            >
              <Toolbar.Button
                focusableWhenDisabled={false}
                disabled={!canCopy}
                className={TOOLBAR_SECONDARY_BTN_CLASSES}
                render={
                  <CopyButton
                    value={logText}
                    variant="secondary"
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
                  className={TOOLBAR_SECONDARY_BTN_CLASSES}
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
                  className={TOOLBAR_SECONDARY_BTN_CLASSES}
                  onClick={onOpenLogFolder}
                >
                  Show in Finder
                </Toolbar.Button>
              ) : null}
              <Toolbar.Button
                focusableWhenDisabled={false}
                className={TOOLBAR_SECONDARY_BTN_CLASSES}
                onClick={onRefresh}
              >
                Refresh
              </Toolbar.Button>
            </Toolbar.Root>

            {logsState.kind === 'loading' ? (
              <Spinner size="sm" label="Loading logs..." srOnly={false} />
            ) : logsState.kind === 'error' ? (
              <p className="m-0 text-xs text-danger" role="alert">
                {logsState.message}
              </p>
            ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
              <pre
                ref={logOutputRef}
                role="log"
                aria-label="Log output"
                className="m-0 max-h-[200px] overflow-auto overscroll-contain rounded-md border-[0.5px] border-[var(--ae-glass-hairline)] bg-[rgb(var(--ae-canvas-rgb)/0.84)] p-2 font-mono text-[11px] leading-[1.4] break-words whitespace-pre-wrap tabular-nums"
                onScroll={handleLogScroll}
              >
                {logText}
              </pre>
            ) : (
              <EmptyState
                variant="inline"
                size="sm"
                title="No log entries yet."
                className="px-0 py-1"
              />
            )}
          </Drawer.Body>
        </Drawer.Popup>
      </Drawer.Portal>
    </Drawer.Root>
  );
}
