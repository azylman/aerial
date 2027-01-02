import { Accordion, Badge, Banner, Button, cn, Heading, Icon, Link, Spinner, StatusDot, type StatusDotTone, Text, Tooltip } from '@aerial/ui';
import { memo, useId, useMemo } from 'react';
import type { VanadisBuildDTO, VanadisChunkDTO } from '../../api/types';
import { usePollingSync } from '../../hooks/usePollingSync';
import { classifyBuildQueueState, computeBuildChunkStats } from '../../lib/builds';
import { InlineMarkdown, Markdown } from '../../lib/markdown';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { BuildStatusBadge, ChunkProgress } from './BuildCard';
import { syncBuildDetail } from './data';
import { buildChunkDag, chunkNumber, chunkPrUrl, chunkStatusBadge, type DagEdgeTone, findBuild, resolveBuildDetail } from './model';

/** The drawer re-fetches its build at the queue's cadence while open and visible. */
export const BUILD_DETAIL_POLL_MS = 5000;

const selectDetail = (s: ConsoleState) => s.builds.detail.data;
const selectDetailError = (s: ConsoleState): string | null => s.builds.detail.error;

const EDGE_TONES = ['completed', 'active', 'failed', 'pending'] as const;

const EDGE_ARROW_FILL_CLASS: Readonly<Record<DagEdgeTone, string>> = {
  completed: 'fill-ok',
  active: 'fill-accent',
  failed: 'fill-danger',
  pending: 'fill-ink-muted',
};

const EDGE_PATH_CLASS: Readonly<Record<DagEdgeTone, string>> = {
  completed: 'stroke-ok stroke-2',
  active: 'stroke-accent stroke-2',
  failed: 'stroke-danger stroke-2',
  pending: 'stroke-ink-muted stroke-2',
};

const NODE_DONE: { readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  port: 'ok',
  surface: 'soft',
};
const NODE_RUN: { readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  port: 'info',
  surface: 'soft',
};
const NODE_FAIL: { readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  port: 'danger',
  surface: 'soft',
};
const NODE_PEND: { readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  port: 'neutral',
  surface: 'default',
};

const NODE_STYLE_MAP: Readonly<Record<string, { readonly port: StatusDotTone; readonly surface: 'default' | 'soft' }>> = {
  completed: NODE_DONE,
  merged: NODE_DONE,
  running: NODE_RUN,
  in_progress: NODE_RUN,
  coding: NODE_RUN,
  pr_opened: NODE_RUN,
  deploying: NODE_RUN,
  failed: NODE_FAIL,
  ci_failed: NODE_FAIL,
  deploy_failed: NODE_FAIL,
  conflict: NODE_FAIL,
};

function TagSection({ label, tags, className }: { readonly label: string; readonly tags: readonly string[]; readonly className: string }) {
  return (
    <div className="chunk-section flex min-w-0 flex-col gap-1">
      <Text as="span" size="xs" tone="muted" weight="bold" className="chunk-section-label">
        {label}
      </Text>
      <div className="chunk-tags-list flex min-w-0 flex-wrap gap-1">
        {tags.map((tag, i) => (
          <Badge
            key={`${tag}-${i}`}
            tone={className.includes('file-tag') ? 'info' : 'accent'}
            className={className}
          >
            {tag}
          </Badge>
        ))}
      </div>
    </div>
  );
}

/** Interactive Sugiyama DAG graph of build chunks laid out with @dagrejs/dagre. */
export function BuildDagGraph({
  buildId,
  chunks,
  activeChunkId,
}: {
  readonly buildId: string;
  readonly chunks: readonly VanadisChunkDTO[];
  readonly activeChunkId?: string | undefined;
}) {
  const svgId = useId();
  const dag = useMemo(() => buildChunkDag(chunks), [chunks]);
  if (dag.ranks.length === 0) return null;

  const gridPatternId = `${svgId}-dag-grid`;
  const arrowId = (tone: DagEdgeTone) => `${svgId}-dag-arrow-${tone}`;

  return (
    <div className="build-dag-viewport mt-2 mb-3 w-full overflow-hidden rounded-md border border-border bg-canvas">
      <div
        role="region"
        aria-label="Build chunk dependency graph"
        tabIndex={0}
        className="w-full overflow-auto overscroll-contain focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset"
      >
        <div className="relative min-w-full w-fit py-1.5">
          <svg
            className="pointer-events-none absolute inset-0 h-full w-full"
            aria-hidden="true"
          >
            <defs>
              <pattern id={gridPatternId} width="16" height="16" patternUnits="userSpaceOnUse">
                <circle cx="8" cy="8" r="1" className="fill-border" />
              </pattern>
            </defs>
            <rect width="100%" height="100%" fill={`url(#${gridPatternId})`} />
          </svg>
          <div
            className="build-dag-graph relative isolate mx-auto w-full shrink-0"
            style={{
              width: `${dag.width}px`,
              minWidth: `${dag.width}px`,
              height: `${dag.height}px`,
            }}
          >
            {dag.edges.length > 0 ? (
            <svg
              className="build-dag-edges pointer-events-none absolute top-0 left-0 z-0 h-full w-full overflow-visible"
              viewBox={`0 0 ${dag.width} ${dag.height}`}
              preserveAspectRatio="none"
              aria-hidden="true"
            >
              <defs>
                {EDGE_TONES.map((tone) => (
                  <marker
                    key={tone}
                    id={arrowId(tone)}
                    viewBox="0 0 10 10"
                    refX="7"
                    refY="5"
                    markerUnits="userSpaceOnUse"
                    markerWidth="8"
                    markerHeight="8"
                    orient="auto-start-reverse"
                  >
                    <path
                      d="M 0 1.5 L 8 5 L 0 8.5 z"
                      className={cn(`build-dag-arrow arrow-${tone}`, EDGE_ARROW_FILL_CLASS[tone])}
                    />
                  </marker>
                ))}
              </defs>
              {dag.edges.map((edge) => (
                <path
                  key={`${edge.fromId}->${edge.toId}`}
                  className={cn(`build-dag-edge edge-${edge.tone}`, 'fill-none', EDGE_PATH_CLASS[edge.tone])}
                  d={edge.path}
                  vectorEffect="non-scaling-stroke"
                  markerEnd={`url(#${arrowId(edge.tone)})`}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeDasharray={edge.tone === 'pending' ? '4 3' : undefined}
                />
              ))}
            </svg>
          ) : null}
          {dag.ranks.map((rankNodes, rankIdx) => (
            <div key={rankIdx} className="build-dag-rank contents" data-rank={rankIdx}>
              {rankNodes.map((node) => {
                const isActive =
                  activeChunkId !== undefined &&
                  (activeChunkId === node.chunk.id || activeChunkId === String(node.number));
                const statusRaw = (node.chunk.status || 'pending').toLowerCase();
                const nodeColors = NODE_STYLE_MAP[statusRaw] ?? NODE_PEND;
                const titleText = node.chunk.title || `Chunk ${node.number}`;
                const leftPct = ((node.x - node.width / 2) / dag.width) * 100;
                const widthPct = (node.width / dag.width) * 100;
                return (
                  <div
                    key={node.chunk.id}
                    className="absolute z-1"
                    style={{
                      left: `${leftPct}%`,
                      top: `${node.y - Math.round(node.height / 2)}px`,
                      width: `${widthPct}%`,
                      height: `${node.height}px`,
                    }}
                  >
                    {node.dependsOn.length > 0 ? (
                      <span
                        className="dag-node-port port-in pointer-events-none absolute -top-1 left-1/2 z-[var(--ae-z-sticky)] inline-flex -translate-x-1/2"
                        aria-hidden="true"
                      >
                        <StatusDot tone={nodeColors.port} />
                      </span>
                    ) : null}
                    <Tooltip.Root>
                      <Tooltip.Trigger
                        render={
                          <button
                            type="button"
                            data-chunk-id={node.chunk.id}
                            data-chunk-index={node.number}
                            aria-label={`${titleText}, chunk ${node.number}, status ${node.status.label}`}
                            aria-current={isActive ? 'true' : undefined}
                            onClick={() =>
                              useConsoleStore.getState().openDrawer({ kind: 'build', id: buildId, chunkId: node.chunk.id })
                            }
                            className={cn(
                              'build-dag-node',
                              `node-status-${statusRaw}`,
                              isActive && 'active',
                              'flex h-full w-full cursor-pointer items-center justify-start overflow-hidden rounded-md border text-left transition-[border-color,background-color] ease-out motion-reduce:transition-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas',
                              isActive
                                ? 'border-accent bg-accent-soft'
                                : 'border-border bg-surface hover:border-accent-border',
                            )}
                          >
                            <span className="block min-w-0 px-2.5 py-1.5">
                              <Text
                                as="span"
                                size="xs"
                                weight="semibold"
                                className="chunk-title line-clamp-3 min-w-0 overflow-hidden whitespace-normal break-words wrap-anywhere"
                              >
                                {titleText}
                              </Text>
                            </span>
                          </button>
                        }
                      />
                      <Tooltip.Portal>
                        <Tooltip.Positioner>
                          <Tooltip.Popup>{titleText}</Tooltip.Popup>
                        </Tooltip.Positioner>
                      </Tooltip.Portal>
                    </Tooltip.Root>
                    {node.hasOutEdge ? (
                      <span
                        className="dag-node-port port-out pointer-events-none absolute -bottom-1 left-1/2 z-[var(--ae-z-sticky)] inline-flex -translate-x-1/2"
                        aria-hidden="true"
                      >
                        <StatusDot tone={nodeColors.port} />
                      </span>
                    ) : null}
                  </div>
                );
              })}
            </div>
          ))}
          </div>
        </div>
      </div>
    </div>
  );
}

/** One chunk card; memoized on the reconciled chunk so unchanged polls skip it. */
export const ChunkCard = memo(function ChunkCard({
  chunk,
  position,
  defaultOpen,
}: {
  readonly chunk: VanadisChunkDTO;
  readonly position: number;
  readonly defaultOpen?: boolean;
}) {
  const number = chunkNumber(chunk, position);
  const status = chunkStatusBadge(chunk.status);
  const prUrl = chunkPrUrl(chunk);
  const files = chunk.target_files ?? [];
  const symbols = chunk.target_symbols ?? [];
  const criteria = chunk.acceptance_criteria ?? [];
  return (
    <div className="chunk-card flex min-w-0 flex-col gap-2 border-t border-border pt-4" data-chunk-index={number}>
      <div className="chunk-header flex min-w-0 flex-wrap items-start justify-between gap-2 max-md:flex-col max-md:gap-1.5">
        <div className="chunk-header-left flex min-w-0 items-center gap-2">
          <Text as="span" size="xs" tone="accent" weight="bold" mono className="chunk-index-badge shrink-0">
            #{number}
          </Text>
          <Heading level={4} size="sm" className="chunk-title min-w-0 break-words">
            {chunk.title || `Chunk ${number}`}
          </Heading>
        </div>
        <div className="chunk-header-right flex min-w-0 flex-wrap items-center gap-1.5">
          {chunk.effort ? (
            <Badge tone="info" className="chunk-effort-badge">
              {chunk.effort}
            </Badge>
          ) : null}
          {chunk.repo ? (
            <Badge tone="neutral" className="chunk-repo-badge">
              {chunk.repo}
            </Badge>
          ) : null}
          <Badge tone={status.tone} className={status.className}>
            {status.label}
          </Badge>
          {prUrl === null ? null : (
            <Link
              href={prUrl}
              external
              aria-label={`Open pull request #${chunk.pr_number} in a new tab`}
              className="chunk-pr-link"
            >
              <span className="inline-flex min-h-11 items-center px-2">
                <Text as="span" size="xs" tone="accent" weight="medium" mono className="inline-flex items-center gap-1">
                  #{chunk.pr_number} <Icon name="external" size={11} />
                </Text>
              </span>
            </Link>
          )}
        </div>
      </div>
      <div className="chunk-body mt-1 flex min-w-0 flex-col gap-2">
        {chunk.instructions ? (
          <div className="chunk-section min-w-0">
            <Accordion.Root
              defaultValue={defaultOpen ? ['instructions'] : []}
            >
              <Accordion.Item value="instructions" className="chunk-instructions-details">
                <Accordion.Header render={<Heading level={5} size="xs" />}>
                  <Accordion.Trigger className="chunk-section-label chunk-instructions-toggle">
                    <span className="flex w-full min-w-0 items-center gap-1.5">
                      <Text as="span" size="xs" tone="info" weight="bold">
                        Instructions
                      </Text>
                      <Text as="span" size="xs" tone="muted" className="ml-auto shrink-0 group-data-[panel-open]:hidden">
                        Expand
                      </Text>
                      <Text as="span" size="xs" tone="muted" className="ml-auto hidden shrink-0 group-data-[panel-open]:inline">
                        Collapse
                      </Text>
                    </span>
                  </Accordion.Trigger>
                </Accordion.Header>
                <Accordion.Panel overflow="visible">
                  <div className="chunk-instructions-box markdown-body min-w-0 pt-1 leading-relaxed break-words wrap-anywhere [&>:last-child]:mb-0">
                    <Text as="div" size="sm" tone="muted">
                      <Markdown source={chunk.instructions} />
                    </Text>
                  </div>
                </Accordion.Panel>
              </Accordion.Item>
            </Accordion.Root>
          </div>
        ) : null}
        {files.length > 0 ? <TagSection label="Target files" tags={files} className="chunk-tag file-tag" /> : null}
        {symbols.length > 0 ? <TagSection label="Target symbols" tags={symbols} className="chunk-tag symbol-tag" /> : null}
        {criteria.length > 0 ? (
          <div className="chunk-section flex min-w-0 flex-col gap-1">
            <Text as="span" size="xs" tone="muted" weight="bold" className="chunk-section-label">
              Acceptance criteria
            </Text>
            <ul className="chunk-criteria-list markdown-body ml-5 min-w-0 list-disc font-sans text-xs leading-relaxed text-ink-muted break-words wrap-anywhere [&>:last-child]:mb-0">
              {criteria.map((c, i) => (
                <li key={`${c}-${i}`}>
                  <InlineMarkdown source={c} />
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </div>
    </div>
  );
});

export interface ContentProps {
  readonly build: VanadisBuildDTO;
  readonly chunks: readonly VanadisChunkDTO[];
  readonly chunkId?: string | undefined;
}

/** Build detail content: summary header, topological DAG graph, and chunk detail overlay. */
export const BuildDetailContent = memo(function BuildDetailContent({ build, chunks, chunkId }: ContentProps) {
  const stats = computeBuildChunkStats({ ...build, chunks });
  const running = classifyBuildQueueState({ ...build, chunks }) === 'running';
  const selectedIndex =
    chunkId !== undefined
      ? chunks.findIndex((c, i) => c.id === chunkId || String(chunkNumber(c, i)) === chunkId)
      : -1;
  const selectedChunk = selectedIndex >= 0 ? chunks[selectedIndex] : undefined;

  return (
    <>
      <div className="build-drawer-header-summary mb-6 min-w-0">
        <div className="build-drawer-title-row mb-3 flex min-w-0 flex-wrap items-center gap-2">
          <BuildStatusBadge build={build} />
          <Badge tone="info" className="build-tier-badge">
            TIER {String(build.tier || 0)}
          </Badge>
          <Badge tone="neutral" className="build-id-pill">
            {build.id || ''}
          </Badge>
        </div>
        <Heading level={3} size="lg" className="build-drawer-title mb-4 min-w-0 break-words">{build.title || build.id}</Heading>
        <section aria-label="Build objective" className="build-drawer-section mb-4 min-w-0">
          <Text as="span" size="xs" tone="info" weight="bold" className="build-drawer-section-label mb-1.5 block">
            Objective
          </Text>
          <div className="build-objective-text markdown-body min-w-0 leading-relaxed break-words wrap-anywhere [&>:last-child]:mb-0">
            <Text as="div" size="sm">
              <Markdown source={build.objective || 'No objective provided'} />
            </Text>
          </div>
        </section>
        {build.shared_context ? (
          <section aria-label="Shared build context" className="build-drawer-section mb-4 min-w-0">
            <Text as="span" size="xs" tone="info" weight="bold" className="build-drawer-section-label mb-1.5 block">
              Shared build context
            </Text>
            <div className="build-context-box min-w-0 border-l-2 border-border pl-3">
              <div
                role="region"
                aria-label="Shared build context content"
                tabIndex={0}
                className="markdown-body max-h-60 min-w-0 overflow-y-auto overscroll-contain leading-relaxed break-words wrap-anywhere focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent [&>:last-child]:mb-0"
              >
                <Text as="div" size="sm" tone="muted">
                  <Markdown source={build.shared_context} />
                </Text>
              </div>
            </div>
          </section>
        ) : null}
        <div className="build-drawer-progress-bar mt-4 mb-6 min-w-0">
          <ChunkProgress stats={stats} suffix="CHUNKS COMPLETED" active={running} />
        </div>
      </div>
      <section aria-label="Build chunk DAG" className="build-drawer-chunks-section mt-6 min-w-0">
        <Heading level={4} size="sm" tone="accent" mono className="chunks-section-title mb-3 tabular-nums">
          BUILD CHUNK DAG ({chunks.length})
        </Heading>
        <div className="chunks-list flex min-w-0 flex-col gap-3">
          {chunks.length === 0 ? (
            <div className="drawer-no-chunks flex items-center justify-center py-6">
              <Text size="sm" tone="muted" mono align="center">No chunks registered</Text>
            </div>
          ) : (
            <>
              <BuildDagGraph buildId={build.id} chunks={chunks} activeChunkId={chunkId} />
              {selectedChunk !== undefined ? (
                <div className="chunk-detail-panel mt-5 flex min-w-0 flex-col gap-3">
                  <Button
                    variant="secondary"
                    size="sm"
                    touchTarget
                    className="chunk-back-btn self-start"
                    onClick={() => useConsoleStore.getState().openDrawer({ kind: 'build', id: build.id })}
                  >
                    <Icon name="arrow-left" size={14} /> Back to Build DAG
                  </Button>
                  <ChunkCard chunk={selectedChunk} position={selectedIndex} defaultOpen />
                </div>
              ) : null}
            </>
          )}
        </div>
      </section>
    </>
  );
});

export function BuildDetail({ id, chunkId }: { readonly id: string; readonly chunkId?: string | undefined }) {
  const poll = useMemo(() => syncBuildDetail(id), [id]);
  usePollingSync(poll, BUILD_DETAIL_POLL_MS, true);

  const detail = useConsoleStore(selectDetail);
  const error = useConsoleStore(selectDetailError);
  const entry = useConsoleStore((s) => findBuild(s.builds.list.data, id));
  const model = useMemo(() => resolveBuildDetail(id, detail, entry), [id, detail, entry]);

  if (model !== null) return <BuildDetailContent build={model.build} chunks={model.chunks} chunkId={chunkId} />;
  if (error !== null) {
    return (
      <Banner tone="danger" role="alert" title="Failed to load build details">
        <Text as="span" size="xs" mono className="min-w-0 wrap-anywhere">
          {error || 'Network error'}
        </Text>
      </Banner>
    );
  }
  return (
    <div className="drawer-loading-box flex items-center justify-center py-6">
      <Spinner size="sm" label={`Loading build telemetry (${id})…`} srOnly={false} />
    </div>
  );
}

/**
 * Build drawer body. It renders the queue entry at once, then the
 * fetched detail, and keeps polling the build while the drawer is open; closing the drawer (or
 * hiding the page) aborts the in-flight request. Keyed by id, so switching builds restarts the poll.
 */
export const BuildDetailPanel = memo(function BuildDetailPanel({
  target,
}: {
  readonly target: { readonly id: string; readonly chunkId?: string | undefined };
}) {
  const storeChunkId = useConsoleStore((s) =>
    s.drawer.kind === 'build' && s.drawer.id === target.id ? s.drawer.chunkId : undefined,
  );
  const chunkId = target.chunkId ?? storeChunkId;
  return <BuildDetail key={target.id} id={target.id} chunkId={chunkId} />;
});
