import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from '../Badge/Badge';
import { Card } from '../Card/Card';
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
            <Badge tone="ok" dot>
              Healthy
            </Badge>
          </Table.Cell>
          <Table.Cell>42 ms</Table.Cell>
        </Table.Row>
        <Table.Row>
          <Table.Cell className="font-mono">haro</Table.Cell>
          <Table.Cell>
            <Badge tone="info" dot="pulse">
              Syncing
            </Badge>
          </Table.Cell>
          <Table.Cell>118 ms</Table.Cell>
        </Table.Row>
        <Table.Row>
          <Table.Cell className="font-mono">vanadis</Table.Cell>
          <Table.Cell>
            <Badge tone="warn">
              Degraded
            </Badge>
          </Table.Cell>
          <Table.Cell>310 ms</Table.Cell>
        </Table.Row>
      </Table.Body>
    </Table.Root>
  ),
};

export const InCard: Story = {
  render: () => (
    <Card padding="none">
      <Table.Root>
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
              <Badge tone="ok" dot>
                Healthy
              </Badge>
            </Table.Cell>
            <Table.Cell>42 ms</Table.Cell>
          </Table.Row>
          <Table.Row>
            <Table.Cell className="font-mono">haro</Table.Cell>
            <Table.Cell>
              <Badge tone="info" dot="pulse">
                Syncing
              </Badge>
            </Table.Cell>
            <Table.Cell>118 ms</Table.Cell>
          </Table.Row>
        </Table.Body>
      </Table.Root>
    </Card>
  ),
};
