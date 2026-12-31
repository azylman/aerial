import type { Meta, StoryObj } from '@storybook/react-vite';
import { Card } from '../Card/Card';
import { Skeleton } from './Skeleton';

const meta: Meta<typeof Skeleton> = {
  title: 'Primitives/Skeleton',
  component: Skeleton,
  args: {
    variant: 'line',
    count: 1,
  },
  argTypes: {
    variant: {
      control: 'select',
      options: ['line', 'block'],
    },
    count: {
      control: { type: 'number', min: 1, max: 6 },
    },
  },
};

export default meta;
type Story = StoryObj<typeof meta>;

export const Line: Story = {};

export const MultipleLines: Story = {
  args: {
    variant: 'line',
    count: 3,
    label: 'Loading details',
  },
};

export const Block: Story = {
  args: {
    variant: 'block',
    label: 'Loading panel',
  },
};

export const CardComposition: Story = {
  render: () => (
    <Card className="max-w-sm">
      <div className="flex min-w-0 flex-1 flex-col gap-4">
        <Skeleton variant="line" count={2} />
        <Skeleton variant="block" label="Loading card body" />
      </div>
    </Card>
  ),
};
