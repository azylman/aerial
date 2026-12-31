import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from '../Badge/Badge';
import { Button } from '../Button/Button';
import { Card, CardBody, CardFooter, CardHeader } from './Card';

const meta: Meta<typeof Card> = {
  title: 'Primitives/Card',
  component: Card,
  args: {
    variant: 'default',
    size: 'md',
    padding: 'md',
    tone: 'default',
    surface: 'default',
    interactive: false,
    selected: false,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['default', 'recessed', 'inset'],
    },
    size: {
      control: 'select',
      options: ['sm', 'md'],
    },
    padding: {
      control: 'select',
      options: ['none', 'xs', 'sm', 'md', 'lg'],
    },
    tone: {
      control: 'select',
      options: ['default', 'accent', 'ok', 'info', 'warn', 'danger'],
    },
    surface: {
      control: 'select',
      options: ['default', 'soft'],
    },
    interactive: {
      control: 'boolean',
    },
    selected: {
      control: 'boolean',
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
    <div className="grid max-w-3xl grid-cols-1 gap-4 md:grid-cols-2">
      <Card variant="default">
        <CardHeader>Default</CardHeader>
        <CardBody className="text-ink-muted">
          Translucent card surface with hairline highlight and no backdrop blur.
        </CardBody>
      </Card>
      <Card variant="recessed">
        <CardHeader>Recessed</CardHeader>
        <CardBody className="text-ink-muted">Flat inset canvas surface for nested cards.</CardBody>
      </Card>
    </div>
  ),
};

export const TonesAndStates: Story = {
  render: () => (
    <div className="grid max-w-5xl grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-4">
      <Card tone="accent">
        <CardHeader>Accent</CardHeader>
        <CardBody className="text-ink-muted">Highlighted accent border tone.</CardBody>
      </Card>
      <Card tone="ok">
        <CardHeader>OK</CardHeader>
        <CardBody className="text-ink-muted">Healthy status border tone.</CardBody>
      </Card>
      <Card tone="info">
        <CardHeader>Info</CardHeader>
        <CardBody className="text-ink-muted">Informational status border tone.</CardBody>
      </Card>
      <Card tone="warn">
        <CardHeader>Warn</CardHeader>
        <CardBody className="text-ink-muted">Warning status border tone.</CardBody>
      </Card>
      <Card tone="danger">
        <CardHeader>Danger</CardHeader>
        <CardBody className="text-ink-muted">Critical error status border tone.</CardBody>
      </Card>
      <Card interactive>
        <CardHeader>Interactive</CardHeader>
        <CardBody className="text-ink-muted">Hover to preview accent border transition.</CardBody>
      </Card>
      <Card selected>
        <CardHeader>Selected</CardHeader>
        <CardBody className="text-ink-muted">Active selection with accent ring.</CardBody>
      </Card>
      <Card padding="none">
        <div className="bg-surface-elevated px-4 py-6 text-center text-xs text-ink-muted">
          Edge-to-edge media slot (padding="none")
        </div>
      </Card>
      <Card tone="info" surface="soft" padding="xs">
        <CardHeader>Soft info</CardHeader>
        <CardBody className="text-ink-muted">Tinted soft surface with xs padding.</CardBody>
      </Card>
      <Card interactive padding="xs" render={<button type="button" />}>
        <CardHeader>Button card</CardHeader>
        <CardBody className="text-ink-muted">Native button via render prop.</CardBody>
      </Card>
    </div>
  ),
};
