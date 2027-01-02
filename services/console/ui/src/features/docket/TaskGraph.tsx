import { Card, cn, Text } from '@aerial/ui';
import type { DocketTaskDTO, DocketTaskSummaryDTO } from '../../api/types';
import { type GraphGroup, graphGroups, statusLabel } from './model';
import { openTask, StatusChip } from './TaskCard';

const GROUP_AREA: Readonly<Record<GraphGroup['key'], string>> = {
  parent: 'min-[720px]:col-start-2 min-[720px]:row-start-1',
  blocked_by: 'min-[720px]:col-start-1 min-[720px]:row-start-2',
  blocks: 'min-[720px]:col-start-3 min-[720px]:row-start-2',
  subtasks: 'min-[720px]:col-start-2 min-[720px]:row-start-3',
  related:
    'min-[720px]:col-span-3 min-[720px]:row-start-4 min-[720px]:flex-row min-[720px]:flex-wrap min-[720px]:items-center',
};

const BEFORE_CENTER_KEYS = new Set<GraphGroup['key']>(['parent', 'blocked_by']);

function GraphNode({ node, isRelated }: { readonly node: DocketTaskSummaryDTO; readonly isRelated: boolean }) {
  const title = node.title || 'Untitled task';
  return (
    <Card
      variant="recessed"
      interactive
      render={
        <button
          type="button"
          data-task-id={node.id}
          aria-label={`Open task #${node.id}: ${title}, status ${statusLabel(node.status)}`}
          onClick={() => openTask(node.id)}
        />
      }
      className={cn(
        'docket-node flex w-full flex-row flex-wrap items-center gap-x-2 gap-y-1.5',
        isRelated && 'min-[720px]:w-auto',
      )}
    >
      <Text as="span" size="xs" tone="accent" mono tabular className="docket-node-id shrink-0">
        #{node.id}
      </Text>
      <Text as="span" size="sm" className="docket-node-title min-w-0 flex-[1_1_8rem] wrap-anywhere">
        {title}
      </Text>
      <StatusChip status={node.status} />
    </Card>
  );
}

function GraphGroupSection({ group }: { readonly group: GraphGroup }) {
  return (
    <section
      className={cn(
        'docket-graph-group flex min-w-0 flex-col gap-1.5',
        `docket-graph-${group.key}`,
        GROUP_AREA[group.key],
      )}
      aria-label={group.label}
    >
      <Text as="span" size="xs" tone="muted" weight="bold" mono uppercase className="docket-graph-label">
        {group.label}
      </Text>
      {group.nodes.map((node) => (
        <GraphNode key={node.id} node={node} isRelated={group.key === 'related'} />
      ))}
    </section>
  );
}

/**
 * The task's dependency neighbourhood on a CSS grid: parent above, blocked-by on the left, the
 * task in the centre, blocks on the right, subtasks below and related along the bottom. Empty
 * groups are omitted; every neighbour retargets the drawer to itself. Groups render in logical
 * DOM order so mobile reading order matches visual layout without CSS order overrides.
 */
export function TaskGraph({ task }: { readonly task: DocketTaskDTO }) {
  const groups = graphGroups(task);
  const beforeCenter = groups.filter((g) => BEFORE_CENTER_KEYS.has(g.key));
  const afterCenter = groups.filter((g) => !BEFORE_CENTER_KEYS.has(g.key));
  return (
    <div
      role="region"
      className="docket-graph grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 min-[720px]:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_minmax(0,1fr)] min-[720px]:items-center"
      aria-label="Task dependency graph"
    >
      {beforeCenter.map((group) => (
        <GraphGroupSection key={group.key} group={group} />
      ))}
      <div className="docket-graph-center min-w-0 min-[720px]:col-start-2 min-[720px]:row-start-2">
        <Card
          variant="recessed"
          selected
          className="docket-node docket-node-current flex w-full flex-row flex-wrap items-center gap-x-2 gap-y-1.5"
          aria-current="true"
        >
          <Text as="span" size="xs" tone="accent" mono tabular className="docket-node-id shrink-0">
            #{task.id}
          </Text>
          <Text as="span" size="sm" className="docket-node-title min-w-0 flex-[1_1_8rem] wrap-anywhere">
            {task.title || 'Untitled task'}
          </Text>
          <StatusChip status={task.status} />
        </Card>
      </div>
      {afterCenter.map((group) => (
        <GraphGroupSection key={group.key} group={group} />
      ))}
    </div>
  );
}
