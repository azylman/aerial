import { useEffect, useState } from 'react';
import { Badge, Button, Card, Icon, Progress, Text, Tooltip } from '@aerial/ui';
import { useDesktopStore } from '../store/desktopStore';

const STARTUP_STEPS = ['Download', 'Prepare', 'Start'] as const;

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
  return (
    <Text as="span" size="xs" tone="muted" tabular>
      {formatDuration(elapsedSeconds)}
    </Text>
  );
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
  const pct = Math.max(0, Math.min(100, Math.round(progress.percent)));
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
  const labelText = progress.message ?? 'Preparing Aerial…';

  return (
    <Card
      role="region"
      aria-label="Aerial setup progress"
      className="w-full"
    >
      {stepIndex !== null ? (
        <nav aria-label="Startup steps" className="min-w-0">
          <ol className="m-0 flex list-none flex-wrap items-center gap-1.5 p-0">
            {STARTUP_STEPS.map((label, idx) => {
              const isDone = idx < stepIndex;
              const isActive = idx === stepIndex;
              const status = isDone ? 'done' : isActive ? 'active' : 'pending';
              return (
                <li
                  key={label}
                  data-step-id={label.toLowerCase()}
                  data-status={status}
                  aria-current={isActive ? 'step' : undefined}
                >
                  <Badge tone={isDone ? 'ok' : isActive ? 'accent' : 'neutral'}>
                    <span aria-hidden="true" className="inline-flex items-center font-mono tabular-nums">
                      {isDone ? <Icon name="check" size={11} /> : idx + 1}
                    </span>
                    <span>
                      {label}
                      {isDone ? (
                        <span className="sr-only"> (completed)</span>
                      ) : !isActive ? (
                        <span className="sr-only"> (pending)</span>
                      ) : null}
                    </span>
                  </Badge>
                </li>
              );
            })}
          </ol>
        </nav>
      ) : null}

      <Progress.Root
        size="sm"
        tone="accent"
        value={isDeterminate ? pct : null}
        aria-valuetext={isDeterminate ? `${pct}%` : labelText}
        className="gap-2.5"
      >
        <div className="flex min-w-0 items-center justify-between gap-2">
          <Progress.Label className="min-w-0 truncate">
            {labelText}
          </Progress.Label>
          <span className="inline-flex shrink-0 items-center gap-2">
            {isDeterminate ? <Progress.Value /> : null}
            {typeof progress.started_at === 'number' && progress.started_at > 0 ? (
              <ElapsedTimer startedAt={progress.started_at} visible={documentVisible} />
            ) : null}
            {onCancel ? (
              <Button
                variant="ghost"
                size="sm"
                disabled={cancelling === true}
                onClick={onCancel}
              >
                {cancelling === true ? 'Cancelling…' : 'Cancel'}
              </Button>
            ) : null}
          </span>
        </div>

        <Progress.Track>
          <Progress.Indicator data-paused={documentVisible ? 'false' : 'true'} />
        </Progress.Track>
      </Progress.Root>

      {metaText ? (
        <Text as="div" size="xs" tone="muted" tabular truncate className="min-w-0">
          {metaText}
        </Text>
      ) : null}
      {detailText ? (
        <Tooltip.Provider>
          <Tooltip.Root>
            <Tooltip.Trigger
              render={
                <button
                  type="button"
                  className="w-full min-w-0 cursor-default rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
                />
              }
            >
              <Text as="span" size="xs" tone="muted" truncate className="block min-w-0">
                {detailText}
              </Text>
            </Tooltip.Trigger>
            <Tooltip.Portal>
              <Tooltip.Positioner>
                <Tooltip.Popup className="break-words">{detailText}</Tooltip.Popup>
              </Tooltip.Positioner>
            </Tooltip.Portal>
          </Tooltip.Root>
        </Tooltip.Provider>
      ) : null}
    </Card>
  );
}
