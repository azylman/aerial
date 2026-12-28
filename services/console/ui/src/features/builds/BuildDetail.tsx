import { Badge, type BadgeTone, Button, Card, cn, Collapsible } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { VanadisBuildDTO, VanadisChunkDTO } from '../../api/types';
import { Icon } from '../../components/Icon';
import { usePollingSync } from '../../hooks/usePollingSync';
import { computeBuildChunkStats } from '../../lib/builds';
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

const EDGE_STROKE: Readonly<Record<DagEdgeTone, string>> = {
  completed: 'var(--accent-emerald)',
  active: 'var(--accent-primary)',
  failed: 'var(--accent-crimson)',
  pending: 'var(--dag-node-pend-accent)',
};

const NODE_DONE = {
  card: 'border-[var(--dag-node-done-border)] border-l-[var(--accent-emerald)] bg-[var(--dag-node-done-bg)] text-[var(--dag-node-done-ink)]',
  port: 'border-[var(--accent-emerald)]',
};
const NODE_RUN = {
  card: 'border-[var(--dag-node-run-border)] border-l-[var(--accent-indigo)] bg-[var(--dag-node-run-bg)] text-[var(--dag-node-run-ink)]',
  port: 'border-[var(--accent-indigo)]',
};
const NODE_FAIL = {
  card: 'border-[var(--dag-node-fail-border)] border-l-[var(--accent-crimson)] bg-[var(--dag-node-fail-bg)] text-[var(--dag-node-fail-ink)]',
  port: 'border-[var(--accent-crimson)]',
};
const NODE_PEND = {
  card: 'border-[var(--dag-node-pend-border)] border-l-[var(--dag-node-pend-accent)] bg-[var(--dag-node-pend-bg)] text-[var(--dag-node-pend-ink)]',
  port: 'border-[var(--dag-node-pend-accent)]',
};

const NODE_STYLE_MAP: Readonly<Record<string, { readonly card: string; readonly port: string }>> = {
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

const CHUNK_DONE: { readonly tone: BadgeTone; readonly extra: string } = {
  tone: 'ok',
  extra: 'border-[var(--dag-node-done-border)] bg-[var(--dag-node-done-bg)] text-[var(--dag-node-done-ink)]',
};
const CHUNK_RUN: { readonly tone: BadgeTone; readonly extra: string } = {
  tone: 'info',
  extra: 'border-[var(--dag-node-run-border)] bg-[var(--dag-node-run-bg)] text-[var(--dag-node-run-ink)]',
};
const CHUNK_FAIL: { readonly tone: BadgeTone; readonly extra: string } = {
  tone: 'danger',
  extra: 'border-[var(--dag-node-fail-border)] bg-[var(--dag-node-fail-bg)] text-[var(--dag-node-fail-ink)]',
};
const CHUNK_PEND: { readonly tone: BadgeTone; readonly extra: string } = {
  tone: 'neutral',
  extra: 'border-[var(--card-border)] bg-[var(--card-elevated)] text-ink-muted',
};

const CHUNK_STATUS_MAP: Readonly<Record<string, { readonly tone: BadgeTone; readonly extra: string }>> = {
  completed: CHUNK_DONE,
  merged: CHUNK_DONE,
  running: CHUNK_RUN,
  in_progress: CHUNK_RUN,
  coding: CHUNK_RUN,
  pr_opened: CHUNK_RUN,
  deploying: CHUNK_RUN,
  failed: CHUNK_FAIL,
  ci_failed: CHUNK_FAIL,
  deploy_failed: CHUNK_FAIL,
  conflict: CHUNK_FAIL,
};

function TagSection({ label, tags, className }: { readonly label: string; readonly tags: readonly string[]; readonly className: string }) {
  return (
    <div className="chunk-section flex flex-col gap-1">
      <span className="chunk-section-label font-[family-name:var(--font-mono)] text-[0.65rem] font-bold tracking-[0.5px] text-[var(--text-dim)]">
        {label}
      </span>
      <div className="chunk-tags-list flex flex-wrap gap-1">
        {tags.map((tag, i) => (
          <Badge
            key={i}
            tone={className.includes('file-tag') ? 'info' : 'accent'}
            size="sm"
            className={cn(className, 'rounded-[4px] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.68rem] leading-normal')}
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
    <div className="build-dag-viewport mt-2 mb-3 w-full overflow-auto rounded-[10px] border border-[var(--card-border)] bg-[var(--dag-bg)] bg-[radial-gradient(var(--dag-dot)_1px,transparent_1px)] bg-[length:16px_16px] py-[0.35rem] [-webkit-overflow-scrolling:touch]">
      <div
        className="build-dag-graph relative mx-auto w-full shrink-0"
        style={{
          width: `${dag.width}px`,
          minWidth: `${dag.width}px`,
          height: `${dag.height}px`,
        }}
      >
        {dag.edges.length > 0 ? (
          <svg
            className="build-dag-edges pointer-events-none absolute top-0 left-0 z-[1] h-full w-full overflow-visible"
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
                    className={`build-dag-arrow arrow-${tone}`}
                    style={{ fill: EDGE_STROKE[tone] }}
                  />
                </marker>
              ))}
            </defs>
            {dag.edges.map((edge) => (
              <path
                key={`${edge.fromId}->${edge.toId}`}
                className={`build-dag-edge edge-${edge.tone}`}
                d={edge.path}
                vectorEffect="non-scaling-stroke"
                markerEnd={`url(#dag-arrow-${edge.tone})`}
                style={{
                  fill: 'none',
                  stroke: EDGE_STROKE[edge.tone],
                  strokeWidth: edge.tone === 'pending' ? '1.85px' : '2px',
                  strokeLinecap: 'round',
                  strokeLinejoin: 'round',
                  ...(edge.tone === 'pending' ? { strokeDasharray: '4 3' } : {}),
                }}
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
                <button
                  key={node.chunk.id}
                  type="button"
                  className={cn(
                    'build-dag-node',
                    `node-status-${statusRaw}`,
                    isActive && 'active',
                    'absolute z-[2] flex cursor-pointer flex-col items-stretch justify-center rounded-lg border border-l-[3.5px] px-2.5 py-1.5 text-left font-[family-name:var(--font-main)] shadow-[0_2px_5px_rgba(20,20,19,0.06)] transition-[border-color,box-shadow,transform,background-color] duration-[180ms] ease-out hover:-translate-y-px hover:border-[var(--accent-primary)] hover:shadow-[0_6px_14px_rgba(20,20,19,0.1)] motion-reduce:transition-none motion-reduce:hover:translate-y-0',
                    nodeColors.card,
                    isActive && 'border-[var(--accent-primary)] shadow-[0_0_0_2px_rgb(var(--ae-accent-rgb)/0.22)]',
                  )}
                  data-chunk-id={node.chunk.id}
                  data-chunk-index={node.number}
                  title={titleText}
                  aria-label={`${titleText}, chunk ${node.number}, status ${node.status.label}`}
                  style={{
                    left: `${leftPct}%`,
                    top: `${node.y - Math.round(node.height / 2)}px`,
                    width: `${widthPct}%`,
                    height: `${node.height}px`,
                  }}
                  onClick={() =>
                    useConsoleStore.getState().openDrawer({ kind: 'build', id: buildId, chunkId: node.chunk.id })
                  }
                >
                  {node.dependsOn.length > 0 ? (
                    <span
                      className={cn(
                        'dag-node-port port-in pointer-events-none absolute -top-1 left-1/2 size-[7px] -translate-x-1/2 rounded-full border-[1.75px] bg-[var(--card-bg)]',
                        nodeColors.port,
                      )}
                      aria-hidden="true"
                    />
                  ) : null}
                  <span className="chunk-title line-clamp-3 min-w-0 overflow-hidden text-[0.72rem] font-semibold leading-[1.24] whitespace-normal text-inherit [overflow-wrap:break-word]">
                    {titleText}
                  </span>
                  {node.hasOutEdge ? (
                    <span
                      className={cn(
                        'dag-node-port port-out pointer-events-none absolute -bottom-1 left-1/2 size-[7px] -translate-x-1/2 rounded-full border-[1.75px] bg-[var(--card-bg)]',
                        nodeColors.port,
                      )}
                      aria-hidden="true"
                    />
                  ) : null}
                </button>
              );
            })}
          </div>
        ))}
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
  const statusStyle = CHUNK_STATUS_MAP[(chunk.status || 'pending').toLowerCase()] ?? CHUNK_PEND;
  const prUrl = chunkPrUrl(chunk);
  const files = chunk.target_files ?? [];
  const symbols = chunk.target_symbols ?? [];
  const criteria = chunk.acceptance_criteria ?? [];
  return (
    <Card
      variant="glass"
      size="sm"
      className="chunk-card gap-2 rounded-lg border-[var(--card-border)] p-3 shadow-[var(--accent-glow)]"
      data-chunk-index={number}
    >
      <div className="chunk-header flex flex-wrap items-start justify-between gap-2 max-md:flex-col max-md:gap-1.5">
        <div className="chunk-header-left flex min-w-0 items-center gap-2">
          <span className="chunk-index-badge font-[family-name:var(--font-mono)] text-[0.75rem] font-extrabold text-accent">
            #{number}
          </span>
          <h4 className="chunk-title m-0 min-w-0 text-[0.85rem] font-semibold text-ink">
            {chunk.title || `Chunk ${number}`}
          </h4>
        </div>
        <div className="chunk-header-right flex flex-wrap items-center gap-1.5">
          {chunk.effort ? (
            <Badge
              tone="info"
              size="sm"
              className="chunk-effort-badge rounded-[4px] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.65rem] leading-normal"
            >
              {chunk.effort}
            </Badge>
          ) : null}
          {chunk.repo ? (
            <Badge
              tone="neutral"
              size="sm"
              className="chunk-repo-badge rounded-[4px] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.65rem] leading-normal text-ink-muted"
            >
              {chunk.repo}
            </Badge>
          ) : null}
          <Badge
            tone={statusStyle.tone}
            size="sm"
            className={cn(
              status.className,
              'rounded-[4px] px-1.5 py-px font-[family-name:var(--font-mono)] text-[0.62rem] font-bold leading-[1.4]',
              statusStyle.extra,
            )}
          >
            {status.label}
          </Badge>
          {prUrl === null ? null : (
            <a
              className="chunk-pr-link inline-flex items-center gap-1 rounded-[4px] border border-[rgb(var(--ae-accent-rgb)/0.3)] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[0.72rem] text-accent no-underline transition-[background-color,border-color] duration-200 hover:border-[var(--accent-primary)] hover:bg-[rgb(var(--ae-accent-rgb)/0.12)] motion-reduce:transition-none"
              href={prUrl}
              target="_blank"
              rel="noopener noreferrer"
            >
              #{chunk.pr_number} <Icon name="external" size={11} />
            </a>
          )}
        </div>
      </div>
      <div className="chunk-body mt-1 flex flex-col gap-2">
        {chunk.instructions ? (
          <Collapsible.Root
            defaultOpen={Boolean(defaultOpen)}
            className="chunk-section chunk-instructions-details gap-1 rounded-[6px] border border-[var(--card-border)] bg-surface-elevated px-2.5 py-1.5"
          >
            <Collapsible.Trigger className="chunk-section-label chunk-instructions-toggle flex w-full cursor-pointer items-center justify-start gap-1.5 rounded-none p-0 font-[family-name:var(--font-mono)] text-[0.65rem] font-bold tracking-[0.5px] text-[var(--accent-indigo)] select-none hover:bg-transparent focus-visible:ring-offset-0 after:ml-auto after:text-[0.6rem] after:text-[var(--text-dim)] after:content-['EXPAND'] data-[panel-open]:after:content-['COLLAPSE']">
              <span className="chunk-instructions-chevron inline-block transition-transform duration-200 group-data-[panel-open]:rotate-90 motion-reduce:transition-none">
                <Icon name="chevron-right" size={11} />
              </span>{' '}
              INSTRUCTIONS
            </Collapsible.Trigger>
            <Collapsible.Panel className="h-auto overflow-visible text-inherit transition-none">
              <div className="chunk-instructions-box markdown-body mt-1.5 rounded-[4px] border border-[var(--card-border)] bg-[var(--card-bg)] px-3 py-2.5 font-[family-name:var(--font-main)] text-[0.8rem] text-ink-muted">
                <Markdown source={chunk.instructions} />
              </div>
            </Collapsible.Panel>
          </Collapsible.Root>
        ) : null}
        {files.length > 0 ? <TagSection label="TARGET FILES" tags={files} className="chunk-tag file-tag" /> : null}
        {symbols.length > 0 ? <TagSection label="TARGET SYMBOLS" tags={symbols} className="chunk-tag symbol-tag" /> : null}
        {criteria.length > 0 ? (
          <div className="chunk-section flex flex-col gap-1">
            <span className="chunk-section-label font-[family-name:var(--font-mono)] text-[0.65rem] font-bold tracking-[0.5px] text-[var(--text-dim)]">
              ACCEPTANCE CRITERIA
            </span>
            <ul className="chunk-criteria-list markdown-body ml-[1.2rem] list-disc font-[family-name:var(--font-main)] text-[0.78rem] text-ink-muted">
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
          <Badge
            tone="info"
            size="sm"
            className="build-tier-badge rounded-[4px] px-[7px] py-0.5 font-[family-name:var(--font-mono)] text-[0.68rem] font-bold leading-normal"
          >
            TIER {String(build.tier || 0)}
          </Badge>
          <span className="build-id-pill rounded-[4px] border border-[var(--card-border)] bg-surface-elevated px-2 py-0.5 font-[family-name:var(--font-mono)] text-[0.72rem] text-[var(--text-dim)]">
            {build.id || ''}
          </span>
        </div>
        <h3 className="build-drawer-title mb-4 text-[1.15rem] font-bold text-ink">{build.title || build.id}</h3>
        <div className="build-drawer-section mb-4">
          <span className="build-drawer-section-label mb-[0.35rem] block font-[family-name:var(--font-mono)] text-[0.7rem] font-bold tracking-[0.5px] text-[var(--accent-indigo)]">
            OBJECTIVE
          </span>
          <div className="build-objective-text markdown-body font-[family-name:var(--font-main)] text-[0.85rem] leading-[1.5] text-ink">
            <Markdown source={build.objective || 'No objective provided'} />
          </div>
        </div>
        {build.shared_context ? (
          <div className="build-drawer-section mb-4">
            <span className="build-drawer-section-label mb-[0.35rem] block font-[family-name:var(--font-mono)] text-[0.7rem] font-bold tracking-[0.5px] text-[var(--accent-indigo)]">
              SHARED BUILD CONTEXT
            </span>
            <div className="build-context-box markdown-body max-h-[240px] overflow-y-auto rounded-[6px] border border-[var(--card-border)] bg-surface-elevated px-3 py-2.5 font-[family-name:var(--font-main)] text-[0.8rem] text-ink-muted">
              <Markdown source={build.shared_context} />
            </div>
          </div>
        ) : null}
        <div className="build-drawer-progress-bar mt-4 mb-6">
          <ChunkProgress stats={stats} suffix="CHUNKS COMPLETED" />
        </div>
      </div>
      <div className="build-drawer-chunks-section mt-6">
        <h4 className="chunks-section-title mb-3 font-[family-name:var(--font-mono)] text-[0.85rem] font-extrabold tracking-[0.5px] text-accent tabular-nums">
          BUILD CHUNK DAG ({chunks.length})
        </h4>
        <div className="chunks-list flex flex-col gap-3">
          {chunks.length === 0 ? (
            <div className="drawer-no-chunks rounded-[6px] bg-surface-elevated p-4 text-center font-[family-name:var(--font-mono)] text-[0.8rem] text-[var(--text-dim)]">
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
                    className="chunk-back-btn h-auto self-start rounded-[6px] border-[var(--card-border)] bg-surface-elevated px-2.5 py-1 font-[family-name:var(--font-mono)] text-[0.75rem] font-semibold text-accent hover:border-[var(--accent-primary)] hover:bg-[var(--card-bg)]"
                    onClick={() => useConsoleStore.getState().openDrawer({ kind: 'build', id: build.id })}
                  >
                    ← Back to Build DAG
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
          <Icon name="alert" />
        </span>
        <p>FAILED TO LOAD BUILD DETAILS</p>
        <span className="empty-sub">{error || 'Network error'}</span>
      </div>
    );
  }
  return (
    <div className="drawer-loading-box flex items-center gap-2 font-[family-name:var(--font-mono)] text-xs text-ink-muted">
      <span className="pulse-dot healthy" /> <span>LOADING BUILD TELEMETRY // {id}...</span>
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
