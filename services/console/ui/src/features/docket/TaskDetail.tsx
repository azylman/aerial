import { Banner, Card, Heading, Icon, Spinner, Text } from '@aerial/ui';
import { memo, useId, useMemo } from 'react';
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
  return <Text as="span" size="xs" tone="muted" mono tabular className="docket-comment-age shrink-0 whitespace-nowrap">{formatTimeAgo(at, now)}</Text>;
}

function Comment({ comment }: { readonly comment: DocketTaskCommentDTO }) {
  return (
    <li className="min-w-0">
      <Card variant="recessed" className="docket-comment min-w-0 gap-0">
        <Text as="div" size="xs" mono className="docket-comment-head mb-1.5 flex min-w-0 items-baseline justify-between gap-2">
          <Text as="span" size="xs" tone="info" weight="bold" mono className="docket-comment-author min-w-0 wrap-anywhere">
            {comment.author || 'unknown'}
          </Text>
          <CommentAge at={comment.created_at} />
        </Text>
        <div className="docket-markdown markdown-body min-w-0 leading-relaxed break-words wrap-anywhere [&>:last-child]:mb-0">
          <Text as="div" size="sm" tone="muted">
            <Markdown source={comment.comment} compact />
          </Text>
        </div>
      </Card>
    </li>
  );
}

const TaskDetailContent = memo(function TaskDetailContent({ task }: { readonly task: DocketTaskDTO }) {
  const comments = task.comments ?? [];
  const headingIdBase = useId();
  const descHeadingId = `${headingIdBase}-desc`;
  const depsHeadingId = `${headingIdBase}-deps`;
  const commentsHeadingId = `${headingIdBase}-comments`;
  return (
    <div className="docket-detail flex min-w-0 flex-col gap-4">
      <div className="docket-detail-head flex min-w-0 flex-wrap items-center gap-2">
        <StatusChip status={task.status} />
        <Text as="span" size="xs" tone="accent" mono tabular className="docket-card-id shrink-0">
          #{task.id}
        </Text>
      </div>
      <Heading level={3} size="md" className="docket-detail-title min-w-0 break-words wrap-anywhere">
        {task.title || 'Untitled task'}
      </Heading>
      <section aria-labelledby={descHeadingId} className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Heading id={descHeadingId} level={4} size="xs" tone="muted" mono className="docket-section-label">
          DESCRIPTION
        </Heading>
        <div className="docket-markdown markdown-body min-w-0 leading-relaxed break-words wrap-anywhere [&>:last-child]:mb-0">
          <Text as="div" size="sm" tone="muted">
            <Markdown source={task.description || 'No description provided'} compact />
          </Text>
        </div>
      </section>
      <section aria-labelledby={depsHeadingId} className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Heading id={depsHeadingId} level={4} size="xs" tone="muted" mono className="docket-section-label">
          DEPENDENCIES
        </Heading>
        <TaskGraph task={task} />
      </section>
      <section aria-labelledby={commentsHeadingId} className="docket-detail-section flex min-w-0 flex-col gap-2">
        <Heading id={commentsHeadingId} level={4} size="xs" tone="muted" mono className="docket-section-label">
          COMMENTS ({comments.length})
        </Heading>
        {comments.length === 0 ? (
          <Card variant="recessed" className="docket-empty items-center justify-center">
            <Text size="xs" tone="muted" mono align="center">NO COMMENTS</Text>
          </Card>
        ) : (
          <ul className="docket-comments flex min-w-0 list-none flex-col gap-2.5">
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
      <Banner
        tone="info"
        role="status"
        icon={<Icon name="ban" size={16} />}
        title={`TASK #${id} NOT FOUND`}
        className="docket-state"
      >
        <Text as="span" size="xs" mono className="docket-state-sub wrap-anywhere">
          It may have been deleted or moved out of the project.
        </Text>
      </Banner>
    );
  }
  if (error !== null) {
    return (
      <Banner tone="danger" role="alert" title="FAILED TO LOAD TASK">
        <Text as="span" size="xs" mono className="docket-state-sub wrap-anywhere">
          {error}
        </Text>
      </Banner>
    );
  }
  return (
    <Card variant="recessed" className="docket-state items-center justify-center">
      <Spinner size="sm" label={`LOADING TASK #${id}...`} srOnly={false} />
    </Card>
  );
}

/**
 * Task drawer body. Keyed by id, so retargeting from a graph node restarts the poll for the new
 * task and aborts the old one.
 */
export const TaskDetailPanel = memo(function TaskDetailPanel({ target }: { readonly target: { readonly id: number } }) {
  return <TaskDetail key={target.id} id={target.id} />;
});
