import { useEffect, useRef } from 'react';
import { Banner, Button, CodeBlock, CopyButton, Drawer, Spinner, Text, Toolbar } from '@aerial/ui';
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
                <Button variant="ghost" size="sm">
                  Done
                </Button>
              }
            />
          </Drawer.Header>

          <Drawer.Body className="flex flex-col gap-2.5">
            <div className="safe-pb flex min-h-0 flex-1 flex-col gap-2.5">
            <Toolbar.Root aria-label="Log actions" className="flex-wrap gap-1.5">
              <Toolbar.Button
                focusableWhenDisabled={false}
                disabled={!canCopy}
                render={
                  <CopyButton
                    value={logText}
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
                  render={
                    <CopyButton
                      value={onCopyDiagnostics}
                      label="Copy Diagnostics"
                      copiedLabel="Copied"
                      failedLabel="Copy Diagnostics"
                      resetDelay={1500}
                    />
                  }
                />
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
              <Spinner size="sm" label="Loading logs…" srOnly={false} />
            ) : logsState.kind === 'error' ? (
              <Banner tone="danger" role="alert">
                <span className="break-words">{logsState.message}</span>
              </Banner>
            ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
              <CodeBlock
                code={logText}
                copyable={false}
                wrap
                maxHeight="min(200px, 45dvh)"
                className="min-h-0"
                preRef={logOutputRef}
                preProps={{
                  role: 'log',
                  'aria-label': 'Log output',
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
            </div>
          </Drawer.Body>
        </Drawer.Popup>
      </Drawer.Portal>
    </Drawer.Root>
  );
}
