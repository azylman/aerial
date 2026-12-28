import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from '../Badge/Badge';
import { Button } from '../Button/Button';
import { Card, CardBody, CardFooter, CardHeader } from './Card';

const meta: Meta<typeof Card> = {
  title: 'Primitives/Card',
  component: Card,
  args: {
    variant: 'surface',
    size: 'md',
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['surface', 'elevated', 'glass'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
    accentBar: {
      control: 'select',
      options: ['ok', 'info', 'warn', 'danger', 'accent'],
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  render: (args) => (
    <Card {...args} className="max-w-md">
      <CardHeader>
        <span>Cluster Status</span>
        <Badge tone="ok" size="sm">
          Online
        </Badge>
      </CardHeader>
      <CardBody>
        <p className="text-ink-muted">
          All three nodes are reporting healthy metrics and zero pending rollouts.
        </p>
      </CardBody>
      <CardFooter>
        <Button size="sm" variant="ghost">
          Details
        </Button>
        <Button size="sm" variant="primary">
          Inspect
        </Button>
      </CardFooter>
    </Card>
  ),
};

export const Variants: Story = {
  render: () => (
    <div className="grid max-w-4xl grid-cols-1 gap-4 md:grid-cols-3">
      <Card variant="surface">
        <CardHeader>Surface</CardHeader>
        <CardBody className="text-ink-muted">Standard card container on canvas.</CardBody>
      </Card>
      <Card variant="elevated">
        <CardHeader>Elevated</CardHeader>
        <CardBody className="text-ink-muted">Raised surface with soft depth shadow.</CardBody>
      </Card>
      <Card variant="glass">
        <CardHeader>Glass</CardHeader>
        <CardBody className="text-ink-muted">Translucent blurred panel using glass tokens.</CardBody>
      </Card>
    </div>
  ),
};

export const AccentBars: Story = {
  render: () => (
    <div className="grid max-w-5xl grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
      {(
        [
          { tone: 'ok', label: 'Uptime', value: '99.98%', badge: 'Nominal' },
          { tone: 'info', label: 'Throughput', value: '1.4k/s', badge: 'Running' },
          { tone: 'warn', label: 'Latency p95', value: '248ms', badge: 'Elevated' },
          { tone: 'danger', label: 'Error rate', value: '1.92%', badge: 'Alert' },
          { tone: 'accent', label: 'Queue depth', value: '12', badge: 'Active' },
        ] as const
      ).map(({ tone, label, value, badge }) => (
        <Card key={tone} size="sm" accentBar={tone}>
          <CardBody className="space-y-2">
            <div className="text-[11px] font-semibold tracking-wide text-ink-muted uppercase">
              {label}
            </div>
            <div className="font-mono text-2xl font-semibold text-ink tabular-nums">{value}</div>
            <Badge tone={tone} size="sm">
              {badge}
            </Badge>
          </CardBody>
        </Card>
      ))}
    </div>
  ),
};
