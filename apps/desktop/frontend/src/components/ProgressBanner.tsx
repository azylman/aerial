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
  const hasKnownTotal = typeof progress.total === 'number' && progress.total > 0;
  let transferText: string | null = null;
  if (typeof progress.downloaded === 'number' && hasKnownTotal) {
    transferText = `${formatBytes(progress.downloaded)} / ${formatBytes(progress.total as number)}`;
  } else if (typeof progress.downloaded === 'number' && progress.downloaded > 0) {
    transferText = `${formatBytes(progress.downloaded)} downloaded`;
  }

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
