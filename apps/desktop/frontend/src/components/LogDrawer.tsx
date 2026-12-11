import { useEffect, useRef, useState } from 'react';
import { useDesktopStore } from '../store/desktopStore';

export interface LogDrawerProps {
  readonly onRefresh: () => void;
  readonly onClose: () => void;
}

export default function LogDrawer({ onRefresh, onClose }: LogDrawerProps) {
  const logsState = useDesktopStore((s) => s.logsState);
  const logOutputRef = useRef<HTMLPreElement>(null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mountedRef = useRef(true);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (logsState.kind !== 'ready') return;
    const el = logOutputRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [logsState]);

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

  return (
    <section className="card log-drawer" aria-label="VM Logs">
      <div className="log-drawer-header">
        <h2 className="section-title">Cluster Logs</h2>
        <div className="log-drawer-actions">
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            disabled={!canCopy}
            onClick={() => {
              void handleCopy();
            }}
          >
            {copied ? 'Copied' : 'Copy'}
          </button>
          <button type="button" className="btn btn-ghost btn-sm" onClick={onRefresh}>
            Refresh
          </button>
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            aria-label="Close logs"
            onClick={onClose}
          >
            Close
          </button>
        </div>
      </div>

      {logsState.kind === 'loading' ? (
        <p className="muted-text">Loading logs...</p>
      ) : logsState.kind === 'error' ? (
        <p className="error-text" role="alert">
          {logsState.message}
        </p>
      ) : logsState.kind === 'ready' && logsState.lines.length > 0 ? (
        <pre ref={logOutputRef} className="log-output tabular-nums">
          {logsState.lines.join('\n')}
        </pre>
      ) : (
        <p className="muted-text">No log entries yet.</p>
      )}
    </section>
  );
}
