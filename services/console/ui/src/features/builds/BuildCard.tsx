import { Accordion, Badge, type BadgeTone, Banner, Card, cn, Progress, Spinner, Text } from '@aerial/ui';
import { memo, useCallback, useMemo, useState } from 'react';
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
    <div className="build-card-dag mt-0.5 flex min-w-0 flex-col gap-3.5">
      {resolvedChunks.length > 0 ? (
        <BuildDagGraph buildId={build.id} chunks={resolvedChunks} />
      ) : isPending ? (
        <div className="overview-build-loading flex items-center justify-center border-y border-border px-3 py-4">
          <Spinner size="sm" label="Loading build chunks…" srOnly={false} />
        </div>
      ) : hasFailed ? (
        <Banner tone="danger" role="alert" className="overview-build-error">
          <Text as="span" size="xs" mono className="min-w-0 wrap-anywhere">
            Failed to load build chunks: {failed}
          </Text>
        </Banner>
      ) : (
        <div className="overview-build-empty flex items-center justify-center border-y border-border px-3 py-4">
          <Text as="span" size="xs" tone="muted" mono align="center">No chunks registered</Text>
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
      className={cn('build-status-badge', `status-${badge.tone}`)}
    >
      <GlyphText icon={badge.icon} text={badge.label} />
    </Badge>
  );
}

/** Completed-chunk header and gradient bar shared by the cards and the drawer. */
export function ChunkProgress({
  stats,
  suffix,
  active = true,
}: {
  readonly stats: BuildChunkStats;
  readonly suffix: string;
  readonly active?: boolean;
}) {
  return (
    <Progress.Root value={stats.percent} size="sm" tone="accent" active={active}>
      <Text as="div" size="xs" tone="muted" mono tabular className="build-chunk-progress-header flex min-w-0 justify-between gap-2">
        <Progress.Label className="build-chunk-progress-label min-w-0 truncate">
          {stats.completed} / {stats.total} {suffix}
        </Progress.Label>
        <Progress.Value className="build-chunk-progress-pct shrink-0">
          {() => `${stats.percent}%`}
        </Progress.Value>
      </Text>
      <Progress.Track size="sm" className="build-progress-bar-bg">
        <Progress.Indicator
          tone="accent"
          className="build-progress-bar-fill"
        />
      </Progress.Track>
    </Progress.Root>
  );
}

function DurationBadge({ text }: { readonly text: string }) {
  return (
    <Badge tone="accent" className="build-duration-badge">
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

  return (
    <Card
      selected={expanded}
      className={cn('build-card min-w-0 justify-between', expanded && 'expanded')}
      data-build-id={build.id || ''}
    >
      <div className="flex w-full min-w-0 flex-col items-stretch justify-between gap-3.5">
        <div className="build-card-header flex min-w-0 items-center justify-between gap-2 max-md:flex-col max-md:items-start max-md:gap-1.5">
          <div className="build-badge-group flex min-w-0 flex-wrap items-center gap-1.5">
            <BuildStatusBadge build={build} />
            <AgentBadge agent={build.agent} />
          </div>
          {running ? <LiveDuration build={build} /> : <DurationBadge text={timing.durationText} />}
        </div>
        <Accordion.Root
          value={expanded ? ['dag'] : []}
          onValueChange={(next) => {
            const open = next.includes('dag');
            if (build.id && open !== expanded) onToggle(build.id);
          }}
        >
          <Accordion.Item value="dag" disabled={!build.id}>
            <Accordion.Header>
              <Accordion.Trigger className="build-card-summary">
                <Text as="span" size="base" weight="bold" className="build-title block min-w-0 break-words">
                  {build.title || build.id || 'Untitled Build'}
                </Text>
              </Accordion.Trigger>
            </Accordion.Header>
            <Accordion.Panel overflow="visible">
              {expanded ? <BuildCardInlineDag build={build} /> : null}
            </Accordion.Panel>
          </Accordion.Item>
        </Accordion.Root>
        <Text as="div" size="xs" tone="muted" mono tabular className="build-timing-meta flex min-w-0 flex-wrap gap-x-3.5 gap-y-1.5">
          <span className="build-time-item min-w-0">
            <Text as="strong" size="xs" tone="muted" weight="bold">Start:</Text> {timing.startText}
          </span>
          {timing.endText ? (
            <span className="build-time-item min-w-0">
              <Text as="strong" size="xs" tone="muted" weight="bold">End:</Text> {timing.endText}
            </span>
          ) : null}
        </Text>
        <div className="build-chunk-progress-wrap mt-1 flex min-w-0 flex-col gap-1.5">
          <ChunkProgress stats={stats} suffix="CHUNKS" active={running} />
        </div>
      </div>
    </Card>
  );
});
