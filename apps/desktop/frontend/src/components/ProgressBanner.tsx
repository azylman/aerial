import { useEffect, useState } from 'react';
import { Banner, Button, cn } from '@aerial/ui';
import { useDesktopStore } from '../store/desktopStore';

const STARTUP_STEPS = ['Download', 'Prepare', 'Start'] as const;

const CHECK_ICON = (
  <svg width="10" height="10" viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <path
      d="M5 12.5L9.5 17L19 7"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

function getStartupStepIndex(stage: string): number | null {
  switch (stage) {
    case 'resolving':
    case 'verifying':
    case 'downloading':
      return 0;
    case 'booting':
    case 'starting':
      return 1;
    case 'waiting_cluster':
      return 2;
    default:
      return null;
  }
}

export function formatBytes(bytes: number): string {
  if (bytes >= 1_000_000_000) {
    return `${(bytes / 1_000_000_000).toFixed(2)} GB`;
  }
  if (bytes >= 1_000_000) {
    return `${(bytes / 1_000_000).toFixed(1)} MB`;
  }
  return `${Math.round(bytes / 1_000)} KB`;
}

function formatSpeed(bytesPerSec: number): string {
  return `${formatBytes(bytesPerSec)}/s`;
}

function formatDuration(totalSeconds: number): string {
  const clamped = Math.max(0, Math.floor(totalSeconds));
  const hours = Math.floor(clamped / 3600);
  const minutes = Math.floor((clamped % 3600) / 60);
  const seconds = clamped % 60;
  if (hours > 0) {
    return `${hours}h ${minutes}m`;
  }
  if (minutes > 0) {
    return `${minutes}m ${seconds}s`;
  }
  return `${seconds}s`;
}

function useDocumentVisible(): boolean {
  const [visible, setVisible] = useState(() =>
    typeof document === 'undefined' ? true : !document.hidden,
  );

  useEffect(() => {
    if (typeof document === 'undefined') {
      return undefined;
    }
    const handleVisibility = () => {
      setVisible(!document.hidden);
    };
    document.addEventListener('visibilitychange', handleVisibility);
    return () => {
      document.removeEventListener('visibilitychange', handleVisibility);
    };
  }, []);

  return visible;
}

interface ElapsedTimerProps {
  readonly startedAt: number;
  readonly visible: boolean;
}

function ElapsedTimer({ startedAt, visible }: ElapsedTimerProps) {
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!visible) {
      return undefined;
    }
    setNow(Date.now());
    const id = window.setInterval(() => {
      setNow(Date.now());
    }, 1000);
    return () => {
      window.clearInterval(id);
    };
  }, [startedAt, visible]);

  const elapsedSeconds = Math.max(0, Math.floor((now - startedAt) / 1000));
  return <span className="text-[11px] text-ink-muted tabular-nums">{formatDuration(elapsedSeconds)}</span>;
}

export interface ProgressBannerProps {
  readonly onCancel?: (() => void) | undefined;
  readonly cancelling?: boolean | undefined;
}

export function ProgressBanner({ onCancel, cancelling }: ProgressBannerProps = {}) {
  const progress = useDesktopStore((s) => s.progress);
  const documentVisible = useDocumentVisible();

  if (!progress) {
    return null;
  }

  const hasKnownTotal = typeof progress.total === 'number' && progress.total > 0;
  const isDeterminate = progress.indeterminate !== true && hasKnownTotal;
  const pct = Math.round(progress.percent);
  const stepIndex = getStartupStepIndex(progress.stage);

  const metaParts: string[] = [];
  if (isDeterminate && typeof progress.downloaded === 'number' && typeof progress.total === 'number') {
    metaParts.push(`${formatBytes(progress.downloaded)} / ${formatBytes(progress.total)}`);
  } else if (typeof progress.downloaded === 'number' && progress.downloaded > 0) {
    metaParts.push(`${formatBytes(progress.downloaded)} downloaded`);
  }

  if (
    typeof progress.part_count === 'number' &&
    progress.part_count > 1 &&
    typeof progress.part_index === 'number' &&
    progress.part_index > 0
  ) {
    metaParts.push(`Part ${progress.part_index} of ${progress.part_count}`);
  }

  if (isDeterminate && typeof progress.bytes_per_sec === 'number' && progress.bytes_per_sec > 0) {
    metaParts.push(formatSpeed(progress.bytes_per_sec));
    if (
      typeof progress.downloaded === 'number' &&
      typeof progress.total === 'number' &&
      progress.downloaded < progress.total
    ) {
      const remainingSeconds = (progress.total - progress.downloaded) / progress.bytes_per_sec;
      metaParts.push(`~${formatDuration(remainingSeconds)} left`);
    }
  }

  const metaText = metaParts.length > 0 ? metaParts.join(' · ') : null;
  const detailText = progress.detail && progress.detail.trim().length > 0 ? progress.detail.trim() : null;
  const labelText = progress.message ?? 'Preparing Aerial...';

  return (
    <Banner
      tone="info"
      size="sm"
      role="region"
      aria-label="Aerial setup progress"
      className="rounded-[10px] border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-3 shadow-[var(--ae-glass-highlight)]"
    >
      <div className="flex w-full min-w-0 flex-col gap-2.5 text-left">
        {stepIndex !== null ? (
          <ol className="m-0 grid list-none grid-cols-3 gap-1.5 p-0" aria-label="Startup steps">
            {STARTUP_STEPS.map((label, idx) => {
              const state = idx < stepIndex ? 'done' : idx === stepIndex ? 'active' : 'pending';
              return (
                <li
                  key={label}
                  className={cn(
                    'inline-flex min-w-0 items-center gap-1.5 text-[11px] font-medium',
                    state === 'active'
                      ? 'font-semibold text-ink'
                      : state === 'done'
                        ? 'text-ink'
                        : 'text-ink-muted',
                  )}
                  data-step-state={state}
                  aria-current={state === 'active' ? 'step' : undefined}
                >
                  <span
                    className={cn(
                      'inline-flex size-4 shrink-0 items-center justify-center rounded-full border',
                      state === 'active'
                        ? 'border-accent bg-[rgb(var(--ae-accent-rgb)/0.16)] text-accent'
                        : state === 'done'
                          ? 'border-ok bg-ok text-canvas'
                          : 'border-border bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)] text-ink-muted',
                    )}
                    aria-hidden="true"
                  >
                    {state === 'done' ? CHECK_ICON : <span className="size-[5px] rounded-full bg-current" />}
                  </span>
                  <span className="min-w-0 truncate">{label}</span>
                </li>
              );
            })}
          </ol>
        ) : null}

        <div className="flex items-center justify-between gap-2 text-xs">
          <span className="min-w-0 truncate">{labelText}</span>
          <span className="inline-flex shrink-0 items-center gap-2">
            {isDeterminate ? <span className="font-semibold tabular-nums">{pct}%</span> : null}
            {typeof progress.started_at === 'number' && progress.started_at > 0 ? (
              <ElapsedTimer startedAt={progress.started_at} visible={documentVisible} />
            ) : null}
            {onCancel ? (
              <Button
                variant="ghost"
                size="sm"
                className="h-6 px-2"
                disabled={cancelling === true}
                onClick={onCancel}
              >
                {cancelling === true ? 'Cancelling...' : 'Cancel'}
              </Button>
            ) : null}
          </span>
        </div>

        <div
          className="relative h-1.5 w-full overflow-hidden rounded-full bg-[rgb(var(--ae-surface-elevated-rgb)/0.72)]"
          role="progressbar"
          aria-label={labelText}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={isDeterminate ? pct : undefined}
          aria-valuetext={isDeterminate ? `${pct}%` : labelText}
        >
          {isDeterminate ? (
            <div
              className="h-full bg-accent transition-[width] duration-150 motion-reduce:transition-none"
              style={{ width: `${pct}%` }}
            />
          ) : (
            <div
              className="h-full w-2/5 origin-left rounded-full bg-accent animate-[ae-indeterminate-slide_1.35s_cubic-bezier(0.4,0,0.2,1)_infinite] will-change-transform data-[paused=true]:[animation-play-state:paused] motion-reduce:w-full motion-reduce:animate-none motion-reduce:opacity-55"
              data-paused={documentVisible ? 'false' : 'true'}
            />
          )}
        </div>

        {metaText ? <div className="min-w-0 truncate text-[11px] text-ink-muted tabular-nums">{metaText}</div> : null}
        {detailText ? (
          <div className="min-w-0 truncate text-[11px] text-ink-muted" title={detailText}>
            {detailText}
          </div>
        ) : null}
      </div>
    </Banner>
  );
}
