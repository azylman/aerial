import { Badge, type BadgeTone, Card, cn, Collapsible, Progress } from '@aerial/ui';
import { type MouseEvent, memo, useCallback, useMemo, useState } from 'react';
import type { VanadisBuildDTO, VanadisChunkDTO } from '../../api/types';
import { AgentBadge } from '../../components/AgentBadge';
import { GlyphText } from '../../components/Glyph';
import { useLiveNow } from '../../hooks/useLiveNow';
import { usePollingSync } from '../../hooks/usePollingSync';
import {
  type BuildChunkStats,
  classifyBuildQueueState,
  computeBuildChunkStats,
  getBuildStatusBadgeInfo,
  getBuildTimingInfo,
} from '../../lib/builds';
import { useConsoleStore } from '../../store/store';
import { BUILD_DETAIL_POLL_MS, BuildDagGraph } from './BuildDetail';
import { syncBuildDetail } from './data';

const EMPTY_CHUNKS: readonly VanadisChunkDTO[] = Object.freeze([]);

const BUILD_TONE: Readonly<Record<string, BadgeTone>> = {
  running: 'ok',
  queued: 'warn',
  completed: 'accent',
  failed: 'danger',
};

function BuildCardInlineDag({ build }: { readonly build: VanadisBuildDTO }) {
  const detailData = useConsoleStore((s) => s.builds.detail.data);
  const isDrawerOpen = useConsoleStore((s) => s.drawer.kind === 'build' && s.drawer.id === build.id);
  const [failed, setFailed] = useState<string | null>(null);
  const hasInlineChunks = Boolean(build.chunks && build.chunks.length > 0);
  const isDetailMatch = (detailData?.build?.id ?? detailData?.entry?.id) === build.id;
  const isTerminal = classifyBuildQueueState(build) === 'completed';

  const poll = useMemo(() => (build.id ? syncBuildDetail(build.id) : null), [build.id]);
  const fetchDetail = useCallback(
    async (signal: AbortSignal) => {
      if (!poll) return;
      setFailed(null);
      await poll(signal);
      if (!signal.aborted) {
        const latest = useConsoleStore.getState().builds.detail;
        if (latest.error) setFailed(latest.error);
      }
    },
    [poll],
  );

  const shouldPoll = Boolean(build.id && !hasInlineChunks && !isDrawerOpen && (!isTerminal || !isDetailMatch));
  usePollingSync(fetchDetail, BUILD_DETAIL_POLL_MS, shouldPoll);

  const resolvedChunks = hasInlineChunks
    ? (build.chunks ?? EMPTY_CHUNKS)
    : isDetailMatch
      ? (detailData?.chunks ?? detailData?.build?.chunks ?? EMPTY_CHUNKS)
      : EMPTY_CHUNKS;
  const isLoaded = hasInlineChunks || isDetailMatch;
  const hasFailed = !isLoaded && failed !== null;
  const isPending = !isLoaded && !hasFailed;

  return (
    <div className="build-card-dag mt-[0.15rem] border-t border-[var(--card-border)] pt-[0.85rem]">
      {resolvedChunks.length > 0 ? (
        <BuildDagGraph buildId={build.id} chunks={resolvedChunks} />
      ) : isPending ? (
        <div className="overview-build-loading flex items-center gap-2 py-2 font-[family-name:var(--font-mono)] text-xs text-ink-muted">
          <span className="pulse-dot healthy" /> LOADING BUILD CHUNKS...
        </div>
      ) : hasFailed ? (
        <div className="overview-build-error py-2 font-[family-name:var(--font-mono)] text-xs text-danger">
          FAILED TO LOAD BUILD CHUNKS // {failed}
        </div>
      ) : (
        <div className="overview-build-empty py-2 font-[family-name:var(--font-mono)] text-xs text-[var(--text-dim)]">
          NO CHUNKS REGISTERED
        </div>
      )}
    </div>
  );
}

/** Status pill shared by the queue cards and the drawer header (getBuildStatusBadgeInfo). */
export function BuildStatusBadge({ build }: { readonly build: VanadisBuildDTO }) {
  const badge = getBuildStatusBadgeInfo(build);
  return (
    <Badge
      tone={BUILD_TONE[badge.tone] ?? 'neutral'}
      size="sm"
      className={cn(
        'build-status-badge',
        `status-${badge.tone}`,
        'rounded-[4px] px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.68rem] font-extrabold leading-normal tracking-[0.6px]',
      )}
    >
      <GlyphText icon={badge.icon} text={badge.label} />
    </Badge>
  );
}

/** Completed-chunk header and gradient bar shared by the cards and the drawer. */
export function ChunkProgress({ stats, suffix }: { readonly stats: BuildChunkStats; readonly suffix: string }) {
  return (
    <Progress.Root value={stats.percent} size="sm" tone="accent" className="gap-[5px]">
      <div className="build-chunk-progress-header flex justify-between font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)] tabular-nums">
        <Progress.Label className="build-chunk-progress-label text-[0.72rem] font-normal text-[var(--text-dim)]">
          {stats.completed} / {stats.total} {suffix}
        </Progress.Label>
        <Progress.Value className="build-chunk-progress-pct text-[0.72rem] text-[var(--text-dim)] tabular-nums">
          {() => `${stats.percent}%`}
        </Progress.Value>
      </div>
      <Progress.Track
        size="sm"
        className="build-progress-bar-bg h-[6px] rounded-[3px] border border-[var(--card-border)] bg-surface-elevated"
      >
        <Progress.Indicator
          tone="accent"
          className="build-progress-bar-fill rounded-[3px] bg-accent transition-[width] duration-300 ease-out motion-reduce:transition-none"
        />
      </Progress.Track>
    </Progress.Root>
  );
}

function DurationBadge({ text }: { readonly text: string }) {
  return (
    <Badge
      tone="accent"
      size="sm"
      className="build-duration-badge rounded-[4px] border-[rgb(var(--ae-accent-rgb)/0.25)] bg-[rgb(var(--ae-accent-rgb)/0.08)] px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.72rem] font-bold leading-normal tabular-nums"
    >
      <GlyphText icon="timer" text={text} />
    </Badge>
  );
}

/** A running build's duration: the only part of a card on the shared 1s clock. */
const LiveDuration = memo(function LiveDuration({ build }: { readonly build: VanadisBuildDTO }) {
  const now = useLiveNow();
  return <DurationBadge text={getBuildTimingInfo(build, now).durationText} />;
});

export interface BuildCardProps {
  readonly build: VanadisBuildDTO;
  readonly expanded: boolean;
  readonly onToggle: (id: string) => void;
}

/**
 * One build queue card. Memoized on the reconciled build object, so a poll that leaves
 * the build unchanged skips it entirely; only a running build's duration ticks. Clicking (or
 * Enter/Space on the focused card) expands the inline chunk DAG; clicking a chunk node in the
 * DAG opens that chunk's detail overlay.
 */
export const BuildCard = memo(function BuildCard({ build, expanded, onToggle }: BuildCardProps) {
  const stats = computeBuildChunkStats(build);
  // Start and end never depend on the clock; only a running build's duration does.
  const timing = getBuildTimingInfo(build, 0);
  const running = classifyBuildQueueState(build) === 'running';

  const toggle = (): void => {
    if (build.id) onToggle(build.id);
  };

  const onCardClick = (event: MouseEvent<HTMLDivElement>): void => {
    if (event.target === event.currentTarget) toggle();
  };

  return (
    <Card
      variant="glass"
      size="md"
      className={cn(
        'build-card relative min-w-0 cursor-pointer justify-between gap-[0.9rem] overflow-hidden border-[var(--card-border)] p-5 shadow-[var(--accent-glow)] transition-[border-color,box-shadow,transform] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] motion-reduce:transition-none',
        expanded
          ? 'expanded border-[var(--accent-primary)] shadow-[0_6px_18px_rgba(20,20,19,0.08)] hover:translate-y-0 hover:border-[var(--accent-primary)]'
          : 'hover:-translate-y-0.5 hover:border-[var(--card-border-hover)] hover:shadow-[0_6px_16px_rgba(20,20,19,0.08)] motion-reduce:hover:translate-y-0',
      )}
      data-build-id={build.id || ''}
      onClick={onCardClick}
    >
      <Collapsible.Root
        open={expanded}
        onOpenChange={(open) => {
          if (build.id && open !== expanded) onToggle(build.id);
        }}
        className="gap-[0.9rem]"
      >
        <Collapsible.Trigger
          nativeButton={false}
          render={<div />}
          className="build-card-summary flex w-full min-w-0 cursor-pointer flex-col items-stretch justify-between gap-[0.9rem] rounded-none p-0 text-left font-normal hover:bg-transparent focus-visible:ring-offset-0"
        >
          <div className="build-card-header flex items-center justify-between gap-2 max-md:flex-col max-md:items-start max-md:gap-1.5">
            <div className="build-badge-group flex flex-wrap items-center gap-1.5">
              <BuildStatusBadge build={build} />
              <AgentBadge agent={build.agent} />
            </div>
            {running ? <LiveDuration build={build} /> : <DurationBadge text={timing.durationText} />}
          </div>
          <div className="build-card-body flex min-w-0 flex-col gap-[0.45rem]">
            <h3 className="build-title min-w-0 text-[0.95rem] font-bold leading-[1.3] text-ink">
              {build.title || build.id || 'Untitled Build'}
            </h3>
            <div className="build-timing-meta flex flex-wrap gap-x-3.5 gap-y-1.5 font-[family-name:var(--font-mono)] text-[0.74rem] text-ink-muted tabular-nums">
              <span className="build-time-item">
                <strong className="font-bold tracking-[0.4px] text-[var(--text-dim)]">START:</strong> {timing.startText}
              </span>
              {timing.endText ? (
                <span className="build-time-item">
                  <strong className="font-bold tracking-[0.4px] text-[var(--text-dim)]">END:</strong> {timing.endText}
                </span>
              ) : null}
            </div>
          </div>
          <div className="build-chunk-progress-wrap mt-1 flex flex-col gap-[5px]">
            <ChunkProgress stats={stats} suffix="CHUNKS" />
          </div>
        </Collapsible.Trigger>
        <Collapsible.Panel className="h-auto overflow-visible text-inherit transition-none">
          {expanded ? <BuildCardInlineDag build={build} /> : null}
        </Collapsible.Panel>
      </Collapsible.Root>
    </Card>
  );
});
