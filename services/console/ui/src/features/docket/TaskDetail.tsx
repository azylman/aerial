import { StatusDot } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { DocketTaskCommentDTO, DocketTaskDTO } from '../../api/types';
import { Icon } from '../../components/Icon';
import { useLiveNow } from '../../hooks/useLiveNow';
import { usePollingSync } from '../../hooks/usePollingSync';
import { formatTimeAgo } from '../../lib/formatters';
import { Markdown } from '../../lib/markdown';
import { type ConsoleState, useConsoleStore } from '../../store/store';
import { syncDocketTask } from './data';
import { resolveTaskDetail, taskMissing } from './model';
import { StatusChip } from './TaskCard';
import { TaskGraph } from './TaskGraph';

/** The drawer re-fetches its task every 15s while open and visible. */
export const TASK_DETAIL_POLL_MS = 15000;

const selectDetail = (s: ConsoleState) => s.docket.detail.data;
const selectDetailError = (s: ConsoleState): string | null => s.docket.detail.error;

/** A comment's age: the only part of the drawer on the shared 1s clock. */
function CommentAge({ at }: { readonly at: string }) {
  const now = useLiveNow();
  return <span className="docket-comment-age whitespace-nowrap text-[var(--text-dim)]">{formatTimeAgo(at, now)}</span>;
}

function Comment({ comment }: { readonly comment: DocketTaskCommentDTO }) {
  return (
    <li className="docket-comment min-w-0 rounded-[10px] border border-[var(--ae-glass-hairline)] bg-surface-elevated px-[0.85rem] py-[0.7rem]">
      <div className="docket-comment-head mb-[0.35rem] flex justify-between gap-2 font-[family-name:var(--font-mono)] text-[0.7rem]">
        <span className="docket-comment-author min-w-0 font-bold text-[var(--accent-indigo)] [overflow-wrap:anywhere]">
          {comment.author || 'unknown'}
        </span>
        <CommentAge at={comment.created_at} />
      </div>
      <div className="docket-markdown markdown-body min-w-0 text-[0.85rem] leading-[1.55] text-ink-muted [overflow-wrap:anywhere]">
        <Markdown source={comment.comment} />
      </div>
    </li>
  );
}

const TaskDetailContent = memo(function TaskDetailContent({ task }: { readonly task: DocketTaskDTO }) {
  const comments = task.comments ?? [];
  return (
    <div className="docket-detail flex min-w-0 flex-col gap-4">
      <div className="docket-detail-head flex items-center gap-2">
        <StatusChip status={task.status} />
        <span className="docket-card-id font-[family-name:var(--font-mono)] text-[0.78rem] text-accent tabular-nums">
          #{task.id}
        </span>
      </div>
      <h3 className="docket-detail-title min-w-0 font-[family-name:var(--font-heading)] text-[1.05rem] text-ink [overflow-wrap:anywhere]">
        {task.title || 'Untitled task'}
      </h3>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <span className="docket-section-label font-[family-name:var(--font-mono)] text-[0.68rem] font-bold tracking-[0.08em] text-[var(--text-dim)]">
          DESCRIPTION
        </span>
        <div className="docket-markdown markdown-body min-w-0 text-[0.85rem] leading-[1.55] text-ink-muted [overflow-wrap:anywhere]">
          <Markdown source={task.description || 'No description provided'} />
        </div>
      </section>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <span className="docket-section-label font-[family-name:var(--font-mono)] text-[0.68rem] font-bold tracking-[0.08em] text-[var(--text-dim)]">
          DEPENDENCIES
        </span>
        <TaskGraph task={task} />
      </section>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <span className="docket-section-label font-[family-name:var(--font-mono)] text-[0.68rem] font-bold tracking-[0.08em] text-[var(--text-dim)]">
          COMMENTS ({comments.length})
        </span>
        {comments.length === 0 ? (
          <div className="docket-empty rounded-xl border border-dashed border-[var(--ae-glass-hairline)] p-4 text-center font-[family-name:var(--font-mono)] text-[0.78rem] text-[var(--text-dim)]">
            NO COMMENTS
          </div>
        ) : (
          <ul className="docket-comments flex list-none flex-col gap-[0.6rem]">
            {comments.map((c) => (
              <Comment key={c.id} comment={c} />
            ))}
          </ul>
        )}
      </section>
    </div>
  );
});

function TaskDetail({ id }: { readonly id: number }) {
  const poll = useMemo(() => syncDocketTask(id), [id]);
  usePollingSync(poll, TASK_DETAIL_POLL_MS, true);

  const detail = useConsoleStore(selectDetail);
  const error = useConsoleStore(selectDetailError);
  const task = resolveTaskDetail(id, detail);

  if (task !== null) return <TaskDetailContent task={task} />;
  if (taskMissing(id, detail)) {
    return (
      <div className="docket-state flex flex-col items-center gap-[0.4rem] px-4 py-8 text-center font-[family-name:var(--font-mono)] text-ink-muted">
        <span className="docket-state-icon">
          <Icon name="ban" />
        </span>
        <p>TASK #{id} NOT FOUND</p>
        <span className="docket-state-sub text-[0.75rem] text-[var(--text-dim)] [overflow-wrap:anywhere]">
          It may have been deleted or moved out of the project.
        </span>
      </div>
    );
  }
  if (error !== null) {
    return (
      <div className="docket-state flex flex-col items-center gap-[0.4rem] px-4 py-8 text-center font-[family-name:var(--font-mono)] text-ink-muted">
        <span className="docket-state-icon text-danger">
          <Icon name="alert" />
        </span>
        <p>FAILED TO LOAD TASK</p>
        <span className="docket-state-sub text-[0.75rem] text-[var(--text-dim)] [overflow-wrap:anywhere]">
          {error}
        </span>
      </div>
    );
  }
  return (
    <div className="docket-state flex flex-col items-center gap-[0.4rem] px-4 py-8 text-center font-[family-name:var(--font-mono)] text-ink-muted">
      <StatusDot tone="ok" size="sm" /> <span>LOADING TASK #{id}...</span>
    </div>
  );
}

/**
 * Task drawer body. Keyed by id, so retargeting from a graph node restarts the poll for the new
 * task and aborts the old one.
 */
export const TaskDetailPanel = memo(function TaskDetailPanel({ target }: { readonly target: { readonly id: number } }) {
  return <TaskDetail key={target.id} id={target.id} />;
});
