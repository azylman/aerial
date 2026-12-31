import { Card, cn, Text } from '@aerial/ui';
import type { DocketTaskDTO, DocketTaskSummaryDTO } from '../../api/types';
import { type GraphGroup, graphGroups } from './model';
import { openTask, StatusChip } from './TaskCard';

const GROUP_AREA: Readonly<Record<GraphGroup['key'], string>> = {
  parent: 'order-1 min-[720px]:order-none min-[720px]:col-start-2 min-[720px]:row-start-1',
  blocked_by: 'order-2 min-[720px]:order-none min-[720px]:col-start-1 min-[720px]:row-start-2',
  blocks: 'order-4 min-[720px]:order-none min-[720px]:col-start-3 min-[720px]:row-start-2',
  subtasks: 'order-5 min-[720px]:order-none min-[720px]:col-start-2 min-[720px]:row-start-3',
  related:
    'order-6 min-[720px]:order-none min-[720px]:col-span-3 min-[720px]:row-start-4 min-[720px]:flex-row min-[720px]:flex-wrap min-[720px]:items-center',
};

function GraphNode({ node, isRelated }: { readonly node: DocketTaskSummaryDTO; readonly isRelated: boolean }) {
  return (
    <Card
      variant="recessed"
      interactive
      render={
        <button
          type="button"
          data-task-id={node.id}
          onClick={() => openTask(node.id)}
        />
      }
      className={cn(
        'docket-node flex w-full flex-row flex-wrap items-center gap-x-2 gap-y-1.5',
        isRelated && 'min-[720px]:w-auto',
      )}
    >
      <Text as="span" size="xs" tone="accent" mono tabular className="docket-node-id">
        #{node.id}
      </Text>
      <Text as="span" size="sm" className="docket-node-title min-w-0 flex-[1_1_8rem] wrap-anywhere">
        {node.title || 'Untitled task'}
      </Text>
      <StatusChip status={node.status} />
    </Card>
  );
}

/**
 * The task's dependency neighbourhood on a CSS grid: parent above, blocked-by on the left, the
 * task in the centre, blocks on the right, subtasks below and related along the bottom. Empty
 * groups are omitted; every neighbour retargets the drawer to itself.
 */
export function TaskGraph({ task }: { readonly task: DocketTaskDTO }) {
  return (
    <div
      className="docket-graph grid grid-cols-[minmax(0,1fr)] gap-3 min-[720px]:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_minmax(0,1fr)] min-[720px]:items-center"
      aria-label="Task dependency graph"
    >
      <div className="docket-graph-center order-3 min-[720px]:order-none min-[720px]:col-start-2 min-[720px]:row-start-2">
        <Card
          variant="recessed"
          selected
          className="docket-node docket-node-current flex w-full flex-row flex-wrap items-center gap-x-2 gap-y-1.5"
          aria-current="true"
        >
          <Text as="span" size="xs" tone="accent" mono tabular className="docket-node-id">
            #{task.id}
          </Text>
          <Text as="span" size="sm" className="docket-node-title min-w-0 flex-[1_1_8rem] wrap-anywhere">
            {task.title || 'Untitled task'}
          </Text>
          <StatusChip status={task.status} />
        </Card>
      </div>
      {graphGroups(task).map((group) => (
        <section
          key={group.key}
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
      ))}
    </div>
  );
}
