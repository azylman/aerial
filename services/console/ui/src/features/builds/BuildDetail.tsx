import { Accordion, Badge, type BadgeTone, Button, Card, type CardProps, cn, Heading, Icon, Link, StatusDot, type StatusDotTone, Text, Tooltip } from '@aerial/ui';

type CardTone = NonNullable<CardProps['tone']>;
import { memo, useMemo } from 'react';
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

const NODE_DONE: { readonly tone: CardTone; readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  tone: 'ok',
  port: 'ok',
  surface: 'soft',
};
const NODE_RUN: { readonly tone: CardTone; readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  tone: 'info',
  port: 'info',
  surface: 'soft',
};
const NODE_FAIL: { readonly tone: CardTone; readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  tone: 'danger',
  port: 'danger',
  surface: 'soft',
};
const NODE_PEND: { readonly tone: CardTone; readonly port: StatusDotTone; readonly surface: 'default' | 'soft' } = {
  tone: 'default',
  port: 'neutral',
  surface: 'default',
};

const NODE_STYLE_MAP: Readonly<Record<string, { readonly tone: CardTone; readonly port: StatusDotTone; readonly surface: 'default' | 'soft' }>> = {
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

const CHUNK_STATUS_MAP: Readonly<Record<string, BadgeTone>> = {
  completed: 'ok',
  merged: 'ok',
  running: 'info',
  in_progress: 'info',
  coding: 'info',
  pr_opened: 'info',
  deploying: 'info',
  failed: 'danger',
  ci_failed: 'danger',
  deploy_failed: 'danger',
  conflict: 'danger',
};

function TagSection({ label, tags, className }: { readonly label: string; readonly tags: readonly string[]; readonly className: string }) {
  return (
    <div className="chunk-section flex flex-col gap-1">
      <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="chunk-section-label">
        {label}
      </Text>
      <div className="chunk-tags-list flex flex-wrap gap-1">
        {tags.map((tag, i) => (
          <Badge
            key={i}
            tone={className.includes('file-tag') ? 'info' : 'accent'}
            size="sm"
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
  const dag = useMemo(() => buildChunkDag(chunks), [chunks]);
  if (dag.ranks.length === 0) return null;

  return (
    <Card variant="recessed" padding="none" className="build-dag-viewport mt-2 mb-3 w-full">
      <div className="w-full overflow-auto [-webkit-overflow-scrolling:touch]">
        <div className="relative min-w-full w-fit py-1.5">
          <svg
            className="pointer-events-none absolute inset-0 h-full w-full"
            aria-hidden="true"
          >
            <defs>
              <pattern id={`dag-grid-${buildId}`} width="16" height="16" patternUnits="userSpaceOnUse">
                <circle cx="8" cy="8" r="1" className="fill-border" />
              </pattern>
            </defs>
            <rect width="100%" height="100%" fill={`url(#dag-grid-${buildId})`} />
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
                    id={`dag-arrow-${tone}`}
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
                  markerEnd={`url(#dag-arrow-${edge.tone})`}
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
                    className="absolute z-10"
                    style={{
                      left: `${leftPct}%`,
                      top: `${node.y - Math.round(node.height / 2)}px`,
                      width: `${widthPct}%`,
                      height: `${node.height}px`,
                    }}
                  >
                    {node.dependsOn.length > 0 ? (
                      <span
                        className="dag-node-port port-in pointer-events-none absolute -top-1 left-1/2 z-20 inline-flex -translate-x-1/2"
                        aria-hidden="true"
                      >
                        <StatusDot tone={nodeColors.port} />
                      </span>
                    ) : null}
                    <Tooltip.Root>
                      <Tooltip.Trigger
                        render={
                          <Card
                            interactive
                            padding="none"
                            tone={nodeColors.tone}
                            selected={isActive}
                            className={cn(
                              'build-dag-node',
                              `node-status-${statusRaw}`,
                              isActive && 'active',
                              'h-full w-full items-stretch justify-center',
                            )}
                            render={
                              <button
                                type="button"
                                data-chunk-id={node.chunk.id}
                                data-chunk-index={node.number}
                                aria-label={`${titleText}, chunk ${node.number}, status ${node.status.label}`}
                                onClick={() =>
                                  useConsoleStore.getState().openDrawer({ kind: 'build', id: buildId, chunkId: node.chunk.id })
                                }
                              />
                            }
                          >
                            <span className="chunk-title line-clamp-3 min-w-0 overflow-hidden px-2.5 py-1.5 text-xs font-semibold leading-tight whitespace-normal text-ink [overflow-wrap:break-word]">
                              {titleText}
                            </span>
                          </Card>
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
                        className="dag-node-port port-out pointer-events-none absolute -bottom-1 left-1/2 z-20 inline-flex -translate-x-1/2"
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
    </Card>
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
  const statusTone = CHUNK_STATUS_MAP[(chunk.status || 'pending').toLowerCase()] ?? 'neutral';
  const prUrl = chunkPrUrl(chunk);
  const files = chunk.target_files ?? [];
  const symbols = chunk.target_symbols ?? [];
  const criteria = chunk.acceptance_criteria ?? [];
  return (
    <Card className="chunk-card gap-2" data-chunk-index={number}>
      <div className="chunk-header flex flex-wrap items-start justify-between gap-2 max-md:flex-col max-md:gap-1.5">
        <div className="chunk-header-left flex min-w-0 items-center gap-2">
          <Text as="span" size="xs" tone="accent" weight="bold" mono className="chunk-index-badge">
            #{number}
          </Text>
          <Heading level={4} size="sm" className="chunk-title m-0 min-w-0">
            {chunk.title || `Chunk ${number}`}
          </Heading>
        </div>
        <div className="chunk-header-right flex flex-wrap items-center gap-1.5">
          {chunk.effort ? (
            <Badge tone="info" size="sm" className="chunk-effort-badge">
              {chunk.effort}
            </Badge>
          ) : null}
          {chunk.repo ? (
            <Badge tone="neutral" size="sm" className="chunk-repo-badge">
              {chunk.repo}
            </Badge>
          ) : null}
          <Badge tone={statusTone} size="sm" className={status.className}>
            {status.label}
          </Badge>
          {prUrl === null ? null : (
            <Link href={prUrl} external className="chunk-pr-link">
              <Text as="span" size="xs" weight="medium" mono className="inline-flex items-center gap-1">
                #{chunk.pr_number} <Icon name="external" size={11} />
              </Text>
            </Link>
          )}
        </div>
      </div>
      <div className="chunk-body mt-1 flex flex-col gap-2">
        {chunk.instructions ? (
          <Card variant="recessed" padding="none" className="chunk-section">
            <Accordion.Root
              defaultValue={defaultOpen ? ['instructions'] : []}
            >
              <Accordion.Item value="instructions" className="chunk-instructions-details">
                <Accordion.Header>
                  <Accordion.Trigger className="chunk-section-label chunk-instructions-toggle">
                    <span className="flex w-full items-center gap-1.5">
                      <Text as="span" size="xs" tone="info" weight="bold" mono uppercase>
                        INSTRUCTIONS
                      </Text>
                      <Text as="span" size="xs" tone="muted" mono className="ml-auto group-data-[panel-open]:hidden">
                        EXPAND
                      </Text>
                      <Text as="span" size="xs" tone="muted" mono className="ml-auto hidden group-data-[panel-open]:inline">
                        COLLAPSE
                      </Text>
                    </span>
                  </Accordion.Trigger>
                </Accordion.Header>
                <Accordion.Panel overflow="visible">
                  <Card className="chunk-instructions-box mt-1.5">
                    <div className="markdown-body font-sans text-sm leading-relaxed text-ink-muted [overflow-wrap:break-word] break-words [&>:last-child]:mb-0">
                      <Markdown source={chunk.instructions} />
                    </div>
                  </Card>
                </Accordion.Panel>
              </Accordion.Item>
            </Accordion.Root>
          </Card>
        ) : null}
        {files.length > 0 ? <TagSection label="TARGET FILES" tags={files} className="chunk-tag file-tag" /> : null}
        {symbols.length > 0 ? <TagSection label="TARGET SYMBOLS" tags={symbols} className="chunk-tag symbol-tag" /> : null}
        {criteria.length > 0 ? (
          <div className="chunk-section flex flex-col gap-1">
            <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="chunk-section-label">
              ACCEPTANCE CRITERIA
            </Text>
            <ul className="chunk-criteria-list markdown-body ml-5 list-disc font-sans text-xs leading-relaxed text-ink-muted [overflow-wrap:break-word] break-words [&>:last-child]:mb-0">
              {criteria.map((c, i) => (
                <li key={i}>
                  <InlineMarkdown source={c} />
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </div>
    </Card>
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
      <div className="build-drawer-header-summary mb-6">
        <div className="build-drawer-title-row mb-3 flex flex-wrap items-center gap-2">
          <BuildStatusBadge build={build} />
          <Badge tone="info" size="sm" className="build-tier-badge">
            TIER {String(build.tier || 0)}
          </Badge>
          <Badge tone="neutral" size="sm" className="build-id-pill">
            {build.id || ''}
          </Badge>
        </div>
        <Heading level={3} size="lg" className="build-drawer-title mb-4">{build.title || build.id}</Heading>
        <div className="build-drawer-section mb-4">
          <Text as="span" size="xs" tone="info" weight="bold" mono uppercase className="build-drawer-section-label mb-1.5 block">
            OBJECTIVE
          </Text>
          <div className="build-objective-text markdown-body font-sans text-sm leading-relaxed text-ink [overflow-wrap:break-word] break-words [&>:last-child]:mb-0">
            <Markdown source={build.objective || 'No objective provided'} />
          </div>
        </div>
        {build.shared_context ? (
          <div className="build-drawer-section mb-4">
            <Text as="span" size="xs" tone="info" weight="bold" mono uppercase className="build-drawer-section-label mb-1.5 block">
              SHARED BUILD CONTEXT
            </Text>
            <Card variant="recessed" className="build-context-box">
              <div className="markdown-body max-h-[240px] overflow-y-auto font-sans text-sm leading-relaxed text-ink-muted [overflow-wrap:break-word] break-words [&>:last-child]:mb-0">
                <Markdown source={build.shared_context} />
              </div>
            </Card>
          </div>
        ) : null}
        <div className="build-drawer-progress-bar mt-4 mb-6">
          <ChunkProgress stats={stats} suffix="CHUNKS COMPLETED" active={running} />
        </div>
      </div>
      <div className="build-drawer-chunks-section mt-6">
        <Heading level={4} size="sm" tone="accent" mono className="chunks-section-title mb-3 tabular-nums">
          BUILD CHUNK DAG ({chunks.length})
        </Heading>
        <div className="chunks-list flex flex-col gap-3">
          {chunks.length === 0 ? (
            <div className="drawer-no-chunks rounded-xl border border-dashed border-border p-4 text-center font-mono text-sm text-ink-muted">
              NO CHUNKS REGISTERED
            </div>
          ) : (
            <>
              <BuildDagGraph buildId={build.id} chunks={chunks} activeChunkId={chunkId} />
              {selectedChunk !== undefined ? (
                <div className="chunk-detail-panel mt-5 flex flex-col gap-3">
                  <Button
                    variant="secondary"
                    size="sm"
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
      </div>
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
      <div className="empty-state">
        <span className="empty-icon text-danger">
          <Icon name="alert" size={14} />
        </span>
        <p>FAILED TO LOAD BUILD DETAILS</p>
        <span className="empty-sub">{error || 'Network error'}</span>
      </div>
    );
  }
  return (
    <Text as="div" size="xs" tone="muted" mono className="drawer-loading-box flex items-center gap-2">
      <StatusDot tone="ok" /> <span>LOADING BUILD TELEMETRY // {id}...</span>
    </Text>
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
