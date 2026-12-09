import { useDesktopStore } from '../store/desktopStore';

export interface LogDrawerProps {
  readonly onRefresh: () => void;
  readonly onClose: () => void;
}

export default function LogDrawer({ onRefresh, onClose }: LogDrawerProps) {
  const logsState = useDesktopStore((s) => s.logsState);

  return (
    <section className="card log-drawer" aria-label="VM Logs">
      <div className="log-drawer-header">
        <h2 className="section-title">Cluster Logs</h2>
        <div className="log-drawer-actions">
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
        <pre className="log-output tabular-nums">{logsState.lines.join('\n')}</pre>
      ) : (
        <p className="muted-text">No log entries yet.</p>
      )}
    </section>
  );
}
