import { Card, Heading, Icon, StatusDot, Text } from '@aerial/ui';
import { memo, useMemo } from 'react';
import type { DocketTaskCommentDTO, DocketTaskDTO } from '../../api/types';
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
  return <Text as="span" size="xs" tone="muted" mono className="docket-comment-age whitespace-nowrap">{formatTimeAgo(at, now)}</Text>;
}

function Comment({ comment }: { readonly comment: DocketTaskCommentDTO }) {
  return (
    <li className="min-w-0">
      <Card variant="recessed" className="docket-comment min-w-0 gap-0">
        <Text as="div" size="xs" mono className="docket-comment-head mb-1.5 flex justify-between gap-2">
          <Text as="span" size="xs" tone="info" weight="bold" mono className="docket-comment-author min-w-0 wrap-anywhere">
            {comment.author || 'unknown'}
          </Text>
          <CommentAge at={comment.created_at} />
        </Text>
        <div className="docket-markdown markdown-body min-w-0 text-sm leading-relaxed text-ink-muted [overflow-wrap:anywhere] break-words [&>:last-child]:mb-0">
          <Markdown source={comment.comment} compact />
        </div>
      </Card>
    </li>
  );
}

const TaskDetailContent = memo(function TaskDetailContent({ task }: { readonly task: DocketTaskDTO }) {
  const comments = task.comments ?? [];
  return (
    <div className="docket-detail flex min-w-0 flex-col gap-4">
      <div className="docket-detail-head flex items-center gap-2">
        <StatusChip status={task.status} />
        <Text as="span" size="xs" tone="accent" mono tabular className="docket-card-id">
          #{task.id}
        </Text>
      </div>
      <Heading level={3} size="md" className="docket-detail-title min-w-0 wrap-anywhere">
        {task.title || 'Untitled task'}
      </Heading>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="docket-section-label">
          DESCRIPTION
        </Text>
        <div className="docket-markdown markdown-body min-w-0 text-sm leading-relaxed text-ink-muted [overflow-wrap:anywhere] break-words [&>:last-child]:mb-0">
          <Markdown source={task.description || 'No description provided'} compact />
        </div>
      </section>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="docket-section-label">
          DEPENDENCIES
        </Text>
        <TaskGraph task={task} />
      </section>
      <section className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="docket-section-label">
          COMMENTS ({comments.length})
        </Text>
        {comments.length === 0 ? (
          <div className="docket-empty rounded-lg border border-dashed border-border p-4 text-center font-mono text-xs text-ink-muted">
            NO COMMENTS
          </div>
        ) : (
          <ul className="docket-comments flex list-none flex-col gap-2.5">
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
      <div className="docket-state flex flex-col items-center gap-1.5 px-4 py-8 text-center font-mono text-ink-muted">
        <span className="docket-state-icon">
          <Icon name="ban" size={14} />
        </span>
        <p>TASK #{id} NOT FOUND</p>
        <Text as="span" size="xs" tone="muted" mono className="docket-state-sub wrap-anywhere">
          It may have been deleted or moved out of the project.
        </Text>
      </div>
    );
  }
  if (error !== null) {
    return (
      <div className="docket-state flex flex-col items-center gap-1.5 px-4 py-8 text-center font-mono text-ink-muted">
        <span className="docket-state-icon text-danger">
          <Icon name="alert" size={14} />
        </span>
        <p>FAILED TO LOAD TASK</p>
        <Text as="span" size="xs" tone="muted" mono className="docket-state-sub wrap-anywhere">
          {error}
        </Text>
      </div>
    );
  }
  return (
    <div className="docket-state flex flex-col items-center gap-1.5 px-4 py-8 text-center font-mono text-ink-muted">
      <StatusDot tone="ok" /> <span>LOADING TASK #{id}...</span>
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
