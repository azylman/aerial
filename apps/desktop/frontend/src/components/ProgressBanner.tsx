import { useDesktopStore } from '../store/desktopStore';

function formatBytes(bytes: number): string {
  if (bytes >= 1024 * 1024 * 1024) {
    return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
  }
  if (bytes >= 1024 * 1024) {
    return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  }
  return `${Math.round(bytes / 1024)} KiB`;
}

export function ProgressBanner() {
  const progress = useDesktopStore((s) => s.progress);
  if (!progress) {
    return null;
  }

  const pct = Math.round(progress.percent);
  const transferText =
    typeof progress.downloaded === 'number' && typeof progress.total === 'number' && progress.total > 0
      ? `${formatBytes(progress.downloaded)} / ${formatBytes(progress.total)}`
      : null;

  return (
    <section className="card progress-card" aria-label="VM setup progress">
      <div className="progress-header">
        <span className="progress-label">{progress.message ?? 'Preparing Aerial VM...'}</span>
        <span className="tabular-nums progress-pct">{pct}%</span>
      </div>
      <div
        className="progress-track"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
      >
        <div className="progress-fill" style={{ width: `${pct}%` }} />
      </div>
      {transferText ? <div className="progress-meta tabular-nums">{transferText}</div> : null}
    </section>
  );
}
