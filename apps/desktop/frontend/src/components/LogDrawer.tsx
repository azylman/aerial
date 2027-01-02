import { useEffect, useRef, useState } from 'react';
import { Banner, Button, CodeBlock, Drawer, Icon, Spinner, Text, Toolbar } from '@aerial/ui';
import { useDesktopStore } from '../store/desktopStore';

const STICK_TO_BOTTOM_THRESHOLD_PX = 24;
const COPY_RESET_DELAY_MS = 1500;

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
  const logsTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const diagTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mountedRef = useRef(true);
  const [logsCopied, setLogsCopied] = useState(false);
  const [diagCopied, setDiagCopied] = useState(false);
  const [liveStatus, setLiveStatus] = useState('');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (logsTimerRef.current !== null) {
        clearTimeout(logsTimerRef.current);
      }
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

  const handleCopyLogs = async () => {
    if (!canCopy || !navigator.clipboard?.writeText) {
      return;
    }
    try {
      await navigator.clipboard.writeText(logText);
      if (!mountedRef.current) return;
      setLogsCopied(true);
      setLiveStatus('Logs copied');
      if (logsTimerRef.current !== null) {
        clearTimeout(logsTimerRef.current);
      }
      logsTimerRef.current = setTimeout(() => {
        logsTimerRef.current = null;
        setLogsCopied(false);
        setLiveStatus('');
      }, COPY_RESET_DELAY_MS);
    } catch {
      if (mountedRef.current) {
        setLogsCopied(false);
        setLiveStatus('Failed to copy logs');
      }
    }
  };

  const handleCopyDiagnostics = async () => {
    if (!onCopyDiagnostics || !navigator.clipboard?.writeText) {
      return;
    }
    try {
      const text = await onCopyDiagnostics();
      await navigator.clipboard.writeText(text);
      if (!mountedRef.current) return;
      setDiagCopied(true);
      setLiveStatus('Diagnostics copied');
      if (diagTimerRef.current !== null) {
        clearTimeout(diagTimerRef.current);
      }
      diagTimerRef.current = setTimeout(() => {
        diagTimerRef.current = null;
        setDiagCopied(false);
        setLiveStatus('');
      }, COPY_RESET_DELAY_MS);
    } catch {
      if (mountedRef.current) {
        setDiagCopied(false);
        setLiveStatus('Failed to copy diagnostics');
      }
    }
  };

  return (
    <Drawer.Root
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
    >
      <Drawer.Portal>
        <Drawer.Backdrop />
        <Drawer.Popup side="bottom" size="md">
          <Drawer.Header>
            <Drawer.Title>Activity Logs</Drawer.Title>
            <Drawer.Close
              render={
                <Button variant="ghost" size="sm" touchTarget aria-label="Close logs">
                  Close
                </Button>
              }
            />
          </Drawer.Header>

          <Drawer.Body className="flex min-w-0 flex-col gap-2.5">
            <Toolbar.Root aria-label="Log actions" className="min-w-0 flex-wrap gap-1.5">
              <Toolbar.Button
                focusableWhenDisabled={false}
                disabled={!canCopy}
                data-copied={logsCopied ? 'true' : undefined}
                onClick={() => {
                  void handleCopyLogs();
                }}
              >
                <Icon name={logsCopied ? 'check' : 'copy'} size={14} />
                <span>{logsCopied ? 'Copied' : 'Copy Logs'}</span>
              </Toolbar.Button>
              {onCopyDiagnostics ? (
                <Toolbar.Button
                  focusableWhenDisabled={false}
                  data-copied={diagCopied ? 'true' : undefined}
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
            <span role="status" aria-live="polite" className="sr-only">
              {liveStatus}
            </span>

            {logsState.kind === 'loading' ? (
              <Spinner size="sm" label="Loading logs…" srOnly={false} />
            ) : logsState.kind === 'error' ? (
              <Banner tone="danger">
                <Text as="span" size="sm" className="break-words">
                  {logsState.message}
                </Text>
              </Banner>
            ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
              <CodeBlock
                code={logText}
                copyable={false}
                wrap
                maxHeight={200}
                className="shrink-0"
                preRef={logOutputRef}
                preProps={{
                  role: 'log',
                  'aria-label': 'Log output',
                  tabIndex: 0,
                  onScroll: handleLogScroll,
                }}
              />
            ) : (
              <div className="flex min-w-0 items-center px-3 py-2.5">
                <Text as="span" size="xs" weight="semibold" tone="muted">
                  No log entries yet.
                </Text>
              </div>
            )}
          </Drawer.Body>
        </Drawer.Popup>
      </Drawer.Portal>
    </Drawer.Root>
  );
}
