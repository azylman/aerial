import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from '../Badge/Badge';
import { Table } from './Table';

const meta: Meta = {
  title: 'Primitives/Table',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Table.Root>
      <caption>Cluster services</caption>
      <Table.Header>
        <Table.Row>
          <Table.Head>Service</Table.Head>
          <Table.Head>Status</Table.Head>
          <Table.Head>Latency (p95)</Table.Head>
        </Table.Row>
      </Table.Header>
      <Table.Body>
        <Table.Row>
          <Table.Cell className="font-mono">eri</Table.Cell>
          <Table.Cell>
            <Badge tone="ok" size="sm" dot>
              Healthy
            </Badge>
          </Table.Cell>
          <Table.Cell>42 ms</Table.Cell>
        </Table.Row>
        <Table.Row>
          <Table.Cell className="font-mono">haro</Table.Cell>
          <Table.Cell>
            <Badge tone="info" size="sm" dot="pulse">
              Syncing
            </Badge>
          </Table.Cell>
          <Table.Cell>118 ms</Table.Cell>
        </Table.Row>
        <Table.Row>
          <Table.Cell className="font-mono">vanadis</Table.Cell>
          <Table.Cell>
            <Badge tone="warn" size="sm">
              Degraded
            </Badge>
          </Table.Cell>
          <Table.Cell>310 ms</Table.Cell>
        </Table.Row>
      </Table.Body>
    </Table.Root>
  ),
};
