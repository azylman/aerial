import { Accordion, Badge, type BadgeTone, Card, cn, Heading, Progress, StatusDot, Text } from '@aerial/ui';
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
    <div className="build-card-dag mt-0.5 border-t border-border pt-3.5">
      {resolvedChunks.length > 0 ? (
        <BuildDagGraph buildId={build.id} chunks={resolvedChunks} />
      ) : isPending ? (
        <div className="overview-build-loading flex items-center gap-2 py-2">
          <StatusDot tone="ok" />{' '}
          <Text as="span" size="xs" tone="muted" mono>LOADING BUILD CHUNKS...</Text>
        </div>
      ) : hasFailed ? (
        <div className="overview-build-error py-2">
          <Text as="span" size="xs" tone="danger" mono>
            FAILED TO LOAD BUILD CHUNKS // {failed}
          </Text>
        </div>
      ) : (
        <div className="overview-build-empty py-2">
          <Text as="span" size="xs" tone="muted" mono>NO CHUNKS REGISTERED</Text>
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
    <Progress.Root value={stats.percent} size="sm" tone="accent" active={active} className="gap-1.5">
      <Text as="div" size="xs" tone="muted" mono tabular className="build-chunk-progress-header flex justify-between">
        <Progress.Label className="build-chunk-progress-label">
          {stats.completed} / {stats.total} {suffix}
        </Progress.Label>
        <Progress.Value className="build-chunk-progress-pct tabular-nums">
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
    <Badge tone="accent" size="sm" className="build-duration-badge tabular-nums">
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
      interactive
      selected={expanded}
      className={cn(
        'build-card relative min-w-0 justify-between gap-3.5 overflow-hidden',
        expanded && 'expanded',
      )}
      data-build-id={build.id || ''}
      onClick={onCardClick}
    >
      <Accordion.Root
        value={expanded ? ['dag'] : []}
        onValueChange={(next) => {
          const open = next.includes('dag');
          if (build.id && open !== expanded) onToggle(build.id);
        }}
        className="gap-3.5"
      >
        <Accordion.Item value="dag">
          <Accordion.Header>
            <Accordion.Trigger
              nativeButton={false}
              render={<div />}
              className="build-card-summary flex w-full min-w-0 cursor-pointer items-center justify-between gap-2 text-left"
            >
              <div className="flex w-full min-w-0 flex-col items-stretch justify-between gap-3.5">
                <div className="build-card-header flex items-center justify-between gap-2 max-md:flex-col max-md:items-start max-md:gap-1.5">
                  <div className="build-badge-group flex flex-wrap items-center gap-1.5">
                    <BuildStatusBadge build={build} />
                    <AgentBadge agent={build.agent} />
                  </div>
                  {running ? <LiveDuration build={build} /> : <DurationBadge text={timing.durationText} />}
                </div>
                <div className="build-card-body flex min-w-0 flex-col gap-2">
                  <Heading level={3} size="md" className="build-title min-w-0">
                    {build.title || build.id || 'Untitled Build'}
                  </Heading>
                  <Text as="div" size="xs" tone="muted" mono tabular className="build-timing-meta flex flex-wrap gap-x-3.5 gap-y-1.5">
                    <span className="build-time-item">
                      <Text as="strong" size="xs" tone="muted" weight="bold" mono uppercase>START:</Text> {timing.startText}
                    </span>
                    {timing.endText ? (
                      <span className="build-time-item">
                        <Text as="strong" size="xs" tone="muted" weight="bold" mono uppercase>END:</Text> {timing.endText}
                      </span>
                    ) : null}
                  </Text>
                </div>
                <div className="build-chunk-progress-wrap mt-1 flex flex-col gap-1.5">
                  <ChunkProgress stats={stats} suffix="CHUNKS" active={running} />
                </div>
              </div>
            </Accordion.Trigger>
          </Accordion.Header>
          <Accordion.Panel overflow="visible">
            {expanded ? <BuildCardInlineDag build={build} /> : null}
          </Accordion.Panel>
        </Accordion.Item>
      </Accordion.Root>
    </Card>
  );
});
