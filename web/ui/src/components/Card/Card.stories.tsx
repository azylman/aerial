import type { Meta, StoryObj } from '@storybook/react-vite';
import { Badge } from '../Badge/Badge';
import { Button } from '../Button/Button';
import { Card } from './Card';

const meta: Meta<typeof Card> = {
  title: 'Primitives/Card',
  component: Card,
  args: {
    variant: 'default',
    padding: 'default',
    interactive: false,
    selected: false,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['default', 'recessed'],
    },
    padding: {
      control: 'select',
      options: ['none', 'default'],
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
      <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink">
        <span>Cluster Status</span>
        <Badge tone="ok">Online</Badge>
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-ink-muted">
          All three nodes are reporting healthy metrics and zero pending rollouts.
        </p>
      </div>
      <footer className="flex min-w-0 items-center justify-end gap-2 border-t border-border pt-3">
        <Button size="sm" variant="ghost">
          Details
        </Button>
        <Button size="sm" variant="primary">
          Inspect
        </Button>
      </footer>
    </Card>
  ),
};

export const Variants: Story = {
  render: () => (
    <div className="grid max-w-3xl grid-cols-1 gap-4 md:grid-cols-2">
      <Card variant="default">
        <div className="border-b border-border pb-3 font-semibold text-ink">Default</div>
        <div className="min-w-0 flex-1 text-ink-muted">
          Translucent card surface with hairline highlight and no backdrop blur.
        </div>
      </Card>
      <Card variant="recessed">
        <div className="border-b border-border pb-3 font-semibold text-ink">Recessed</div>
        <div className="min-w-0 flex-1 text-ink-muted">Flat inset canvas surface for nested cards.</div>
      </Card>
    </div>
  ),
};

export const States: Story = {
  render: () => (
    <div className="grid max-w-5xl grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-4">
      <Card interactive>
        <div className="border-b border-border pb-3 font-semibold text-ink">Interactive</div>
        <div className="min-w-0 flex-1 text-ink-muted">Hover to preview accent border transition.</div>
      </Card>
      <Card selected>
        <div className="border-b border-border pb-3 font-semibold text-ink">Selected</div>
        <div className="min-w-0 flex-1 text-ink-muted">Active selection with accent ring.</div>
      </Card>
      <Card padding="none">
        <div className="bg-surface-elevated px-4 py-6 text-center text-xs text-ink-muted">
          Edge-to-edge media slot (padding="none")
        </div>
      </Card>
      <Card interactive render={<button type="button" />}>
        <div className="border-b border-border pb-3 font-semibold text-ink">Button card</div>
        <div className="min-w-0 flex-1 text-ink-muted">Native button via render prop.</div>
      </Card>
    </div>
  ),
};
