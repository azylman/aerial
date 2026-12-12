import { useEffect, useRef, useState } from 'react';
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
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const diagTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mountedRef = useRef(true);
  const [copied, setCopied] = useState(false);
  const [diagCopied, setDiagCopied] = useState(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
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

  const handleCopy = async () => {
    if (logsState.kind !== 'ready' || logsState.lines.length === 0) {
      return;
    }
    if (!navigator.clipboard?.writeText) {
      return;
    }
    try {
      await navigator.clipboard.writeText(logsState.lines.join('\n'));
      if (!mountedRef.current) return;
      setCopied(true);
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = setTimeout(() => {
        copyTimerRef.current = null;
        setCopied(false);
      }, 1500);
    } catch {
      // Clipboard write may be denied in restricted contexts.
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
    <section className="card log-drawer" aria-label="Activity Logs">
      <div className="log-drawer-header">
        <h3 className="group-heading">Activity Logs</h3>
        <button
          type="button"
          className="btn btn-ghost btn-sm"
          aria-label="Close logs"
          onClick={onClose}
        >
          Done
        </button>
      </div>

      <div className="log-toolbar" role="toolbar" aria-label="Log actions">
        <button
          type="button"
          className="btn btn-sm"
          disabled={!canCopy}
          onClick={() => {
            void handleCopy();
          }}
        >
          {copied ? 'Copied' : 'Copy Logs'}
        </button>
        {onCopyDiagnostics ? (
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => {
              void handleCopyDiagnostics();
            }}
          >
            {diagCopied ? 'Copied' : 'Copy Diagnostics'}
          </button>
        ) : null}
        {onOpenLogFolder ? (
          <button type="button" className="btn btn-sm" onClick={onOpenLogFolder}>
            Show in Finder
          </button>
        ) : null}
        <button type="button" className="btn btn-sm" onClick={onRefresh}>
          Refresh
        </button>
      </div>

      {logsState.kind === 'loading' ? (
        <p className="muted-text">Loading logs...</p>
      ) : logsState.kind === 'error' ? (
        <p className="error-text" role="alert">
          {logsState.message}
        </p>
      ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
        <pre
          ref={logOutputRef}
          className="log-output tabular-nums"
          onScroll={handleLogScroll}
        >
          {logsState.lines.join('\n')}
        </pre>
      ) : (
        <p className="muted-text">No log entries yet.</p>
      )}
    </section>
  );
}
